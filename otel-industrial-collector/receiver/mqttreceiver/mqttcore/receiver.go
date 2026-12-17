// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	encodingext "github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"
	"golang.org/x/text/encoding"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

type (
	logsDecodeFunc    func(ctx context.Context, payload []byte, md client.Metadata) (plog.Logs, error)
	metricsDecodeFunc func(ctx context.Context, payload []byte, md client.Metadata) (pmetric.Metrics, error)
)

type mqttReceiver struct {
	settings receiver.Settings
	config   *Config
	resolved *resolvedDecoder
	release  func()

	mu        sync.Mutex
	refs      int
	metrics   consumer.Metrics
	logs      consumer.Logs
	transport transport.Transport
	decoder   decoder.Decoder
	decLogs   logsDecodeFunc
	decMetric metricsDecodeFunc
	charset   encoding.Encoding
}

func newReceiver(set receiver.Settings, cfg *Config, dec *resolvedDecoder, release func()) *mqttReceiver {
	return &mqttReceiver{settings: set, config: cfg, resolved: dec, release: release}
}

func (r *mqttReceiver) setMetrics(next consumer.Metrics) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metrics = next
}

func (r *mqttReceiver) setLogs(next consumer.Logs) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = next
}

// Start starts the shared receiver the first time it is called.
func (r *mqttReceiver) Start(ctx context.Context, host component.Host) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refs++
	if r.refs > 1 {
		return nil
	}
	if err := r.start(ctx, host); err != nil {
		r.refs--
		return err
	}
	return nil
}

func (r *mqttReceiver) start(ctx context.Context, host component.Host) error {
	logger := r.settings.Logger
	var (
		filters []string
		handle  transport.Handler
		events  transport.Events
	)
	if r.resolved == nil {
		charset, id, err := r.config.payloadMode()
		if err != nil {
			return err
		}
		filters = r.config.Topics
		if id != nil {
			if err := r.resolveEncoding(host, *id); err != nil {
				return err
			}
			handle = r.handleEncoded
		} else {
			r.charset = charset
			handle = r.handleRaw
		}
	} else {
		f, dcfg := r.resolved.factory, r.resolved.config
		dec, err := f.Create(decoder.Settings{Logger: logger, Metrics: r.metrics, Logs: r.logs}, dcfg)
		if err != nil {
			return err
		}
		r.decoder = dec
		filters = r.config.Topics
		if len(filters) == 0 {
			filters = f.TopicFilters(dcfg)
		}
		handle = dec.Handle
		if lh, ok := dec.(decoder.LifecycleHandler); ok {
			events = transport.Events{ClientConnected: lh.ClientConnected, ClientDisconnected: lh.ClientDisconnected}
		}
	}

	t, err := r.newTransport(ctx, events)
	if err != nil {
		return err
	}
	if err := t.Start(ctx, filters, r.wrap(handle)); err != nil {
		return err
	}
	r.transport = t
	if r.decoder != nil {
		if err := r.decoder.Start(ctx, t); err != nil {
			return errors.Join(err, t.Shutdown(ctx))
		}
	}
	logger.Info("mqtt receiver started",
		zap.String("mode", r.mode()), zap.Strings("topics", filters))
	return nil
}

func (r *mqttReceiver) mode() string {
	if r.config.Mode == "" {
		return ModeClient
	}
	return r.config.Mode
}

func (r *mqttReceiver) newTransport(ctx context.Context, events transport.Events) (transport.Transport, error) {
	logger := r.settings.Logger
	if r.mode() == ModeBroker {
		return transport.NewBroker(transport.BrokerSettings{
			Endpoint: r.config.Broker.AddrConfig.Endpoint,
			Events:   events,
			Logger:   logger,
		}), nil
	}
	c := r.config.Client
	tlsCfg, err := c.TLS.LoadTLSConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("client.tls: %w", err)
	}
	return transport.NewClient(transport.ClientSettings{
		ServerURL:     c.Endpoint,
		ClientID:      c.ClientID,
		Username:      c.Username,
		Password:      string(c.Password),
		TLS:           tlsCfg,
		SessionExpiry: c.SessionExpiry,
		KeepAlive:     c.KeepAlive,
		SharedGroup:   c.SharedGroup,
		Logger:        logger,
	}), nil
}

func (r *mqttReceiver) resolveEncoding(host component.Host, id component.ID) error {
	ext, ok := host.GetExtensions()[id]
	if !ok {
		return fmt.Errorf("encoding extension %q not found", id)
	}
	if r.logs != nil {
		switch e := ext.(type) {
		case encodingext.LogsMessageDecoderExtension:
			r.decLogs = func(ctx context.Context, b []byte, md client.Metadata) (plog.Logs, error) {
				return e.DecodeLogs(ctx, b, encodingext.WithMessageMetadata(md))
			}
		case encodingext.LogsUnmarshalerExtension:
			r.decLogs = func(_ context.Context, b []byte, _ client.Metadata) (plog.Logs, error) { return e.UnmarshalLogs(b) }
		default:
			return fmt.Errorf("encoding extension %q cannot decode logs", id)
		}
	}
	if r.metrics != nil {
		switch e := ext.(type) {
		case encodingext.MetricsMessageDecoderExtension:
			r.decMetric = func(ctx context.Context, b []byte, md client.Metadata) (pmetric.Metrics, error) {
				return e.DecodeMetrics(ctx, b, encodingext.WithMessageMetadata(md))
			}
		case encodingext.MetricsUnmarshalerExtension:
			r.decMetric = func(_ context.Context, b []byte, _ client.Metadata) (pmetric.Metrics, error) {
				return e.UnmarshalMetrics(b)
			}
		default:
			return fmt.Errorf("encoding extension %q cannot decode metrics", id)
		}
	}
	return nil
}

// wrap puts the message metadata in the context, so processors can read the
// topic, and acknowledges messages that failed permanently so they are not
// redelivered forever.
func (r *mqttReceiver) wrap(h transport.Handler) transport.Handler {
	return func(ctx context.Context, msg transport.Message) error {
		md := messageMetadata(msg)
		ctx = client.NewContext(ctx, client.Info{Metadata: md})
		err := h(ctx, msg)
		if err != nil && consumererror.IsPermanent(err) {
			r.settings.Logger.Warn("dropping message",
				zap.String("topic", msg.Topic), zap.String("client_id", msg.ClientID), zap.Error(err))
			return nil
		}
		return err
	}
}

func (r *mqttReceiver) handleEncoded(ctx context.Context, msg transport.Message) error {
	md := client.FromContext(ctx).Metadata
	if r.decLogs != nil {
		ld, err := r.decLogs(ctx, msg.Payload, md)
		if err != nil {
			return consumererror.NewPermanent(err)
		}
		if err := r.logs.ConsumeLogs(ctx, ld); err != nil {
			return err
		}
	}
	if r.decMetric != nil {
		m, err := r.decMetric(ctx, msg.Payload, md)
		if err != nil {
			return consumererror.NewPermanent(err)
		}
		if err := r.metrics.ConsumeMetrics(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// handleRaw passes the payload through as one log record, as the tcplog
// receiver does: the body is the payload decoded with the charset, and the
// message metadata becomes record attributes.
func (r *mqttReceiver) handleRaw(ctx context.Context, msg transport.Message) error {
	body, err := r.charset.NewDecoder().Bytes(msg.Payload)
	if err != nil {
		return consumererror.NewPermanent(fmt.Errorf("decode payload: %w", err))
	}
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	sl.Scope().SetName(scopeName)
	lr := sl.LogRecords().AppendEmpty()
	lr.SetObservedTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	lr.Body().SetStr(string(body))
	attrs := lr.Attributes()
	attrs.PutStr(MetadataTopic, msg.Topic)
	attrs.PutInt(MetadataQoS, int64(msg.QoS))
	attrs.PutBool(MetadataRetain, msg.Retain)
	if msg.ClientID != "" {
		attrs.PutStr(MetadataClientID, msg.ClientID)
	}
	if msg.ContentType != "" {
		attrs.PutStr(MetadataContentType, msg.ContentType)
	}
	for k, vs := range msg.UserProperties {
		if len(vs) == 1 {
			attrs.PutStr(MetadataUserPropertyPrefix+k, vs[0])
			continue
		}
		s := attrs.PutEmptySlice(MetadataUserPropertyPrefix + k)
		for _, v := range vs {
			s.AppendEmpty().SetStr(v)
		}
	}
	return r.logs.ConsumeLogs(ctx, ld)
}

// Shutdown stops the shared receiver when its last user shuts down.
func (r *mqttReceiver) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refs > 0 {
		r.refs--
	}
	if r.refs > 0 {
		return nil
	}
	r.release()
	var errs error
	if r.decoder != nil {
		errs = errors.Join(errs, r.decoder.Shutdown(ctx))
	}
	if r.transport != nil {
		errs = errors.Join(errs, r.transport.Shutdown(ctx))
	}
	return errs
}
