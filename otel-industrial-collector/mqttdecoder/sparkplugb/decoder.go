package sparkplugb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/otlp"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug"
	sparkproto "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug/proto"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

var (
	// ErrUnexpectedTopic is returned for messages that are not Sparkplug B
	// node or device data.
	ErrUnexpectedTopic = errors.New("unexpected topic")
)

type sparkplugDecoder struct {
	settings     decoder.Settings
	config       Config
	allowMetrics map[string]bool
	denyMetrics  map[string]bool

	lock       sync.Mutex
	state      otlp.SparkplugState
	lastUpdate time.Time

	cancelFlush context.CancelFunc
	flushDone   chan struct{}
}

func newDecoder(set decoder.Settings, cfg Config) *sparkplugDecoder {
	d := &sparkplugDecoder{
		settings: set,
		config:   cfg,
		state:    otlp.SparkplugState{}.Init(),
	}
	if len(cfg.Metrics) != 0 {
		d.allowMetrics = map[string]bool{}
		for _, allow := range cfg.Metrics {
			d.allowMetrics[allow] = true
		}
	}
	d.denyMetrics = make(map[string]bool, len(cfg.DenyMetrics))
	for _, deny := range cfg.DenyMetrics {
		d.denyMetrics[deny] = true
	}
	return d
}

func (d *sparkplugDecoder) Start(ctx context.Context, host decoder.Host) error {
	if d.config.HostID != "" {
		if err := host.Publish(ctx, "STATE/"+d.config.HostID, []byte("ONLINE"), true); err != nil {
			return err
		}
	}
	d.startFlushing(ctx)
	return nil
}

func (d *sparkplugDecoder) Shutdown(ctx context.Context) error {
	if d.cancelFlush != nil {
		d.cancelFlush()
	}
	if d.flushDone != nil {
		select {
		case <-d.flushDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Handle decodes one message into the snapshot state. Every error is
// permanent: the same message would fail again if redelivered.
func (d *sparkplugDecoder) Handle(_ context.Context, msg transport.Message) error {
	if err := d.onMessage(msg); err != nil {
		return consumererror.NewPermanent(err)
	}
	return nil
}

func (d *sparkplugDecoder) startFlushing(startCtx context.Context) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(startCtx))
	d.cancelFlush = cancel
	done := make(chan struct{})
	d.flushDone = done
	go func() {
		defer close(done)
		ticker := time.NewTicker(d.config.FlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				d.flush(ctx)
			}
		}
	}()
}

func (d *sparkplugDecoder) onMessage(msg transport.Message) error {
	if !strings.HasPrefix(msg.Topic, sparkplug.BTopicPrefix) {
		return fmt.Errorf("%w: %s", ErrUnexpectedTopic, msg.Topic)
	}

	topic, err := sparkplug.ParseTopic(msg.Topic)
	if err != nil {
		return fmt.Errorf("parse topic: %w: %s", err, msg.Topic)
	}

	b := &sparkproto.Payload{}
	if err := proto.Unmarshal(msg.Payload, b); err != nil {
		return fmt.Errorf("payload unmarshal: %v: %w", msg.Topic, err)
	}

	return d.sparkplugPayload(topic, b)
}

func (d *sparkplugDecoder) sparkplugPayload(topic sparkplug.Topic, payload *sparkproto.Payload) error {
	d.lock.Lock()
	defer d.lock.Unlock()

	d.lastUpdate = time.Now()

	switch topic.MessageType {
	case sparkplug.NDATA, sparkplug.NBIRTH, sparkplug.NDEATH:
		return d.sparkplugNodePayload(topic, payload)
	case sparkplug.DDATA, sparkplug.DBIRTH, sparkplug.DDEATH:
		return d.sparkplugDevicePayload(topic, payload)
	}
	// Node and device commands are not telemetry.
	return fmt.Errorf("%w: %v", ErrUnexpectedTopic, topic.MessageType)
}

func (d *sparkplugDecoder) sparkplugNodePayload(topic sparkplug.Topic, payload *sparkproto.Payload) error {
	node := d.state.Get(topic.GroupID).Get(topic.EdgeNodeID)
	return node.Visit(topic, payload)
}

func (d *sparkplugDecoder) sparkplugDevicePayload(topic sparkplug.Topic, payload *sparkproto.Payload) error {
	node := d.state.Get(topic.GroupID).Get(topic.EdgeNodeID)
	device := node.Get(topic.DeviceID)
	return device.Visit(topic, payload)
}

func (d *sparkplugDecoder) nodeToResource(groupID sparkplug.GroupID, edgeNodeID sparkplug.EdgeNodeID, node otlp.EdgeNodeState) pmetric.Metrics {
	m := pmetric.NewMetrics()
	rm := m.ResourceMetrics().AppendEmpty()

	rm.Resource().Attributes().PutStr(
		"group_id",
		string(groupID),
	)
	rm.Resource().Attributes().PutStr(
		"edgenode_id",
		string(edgeNodeID),
	)

	for _, metric := range node.Store.NameMap {
		switch {

		case metric.Name == "bdSeq":
			continue

		case hasPrefix(metric.Name, d.config.NodeControlPrefix):
			continue

		case hasPrefix(metric.Name, d.config.NodePropertiesPrefix):
			anyValue(metric.Value).CopyTo(
				rm.Resource().Attributes().PutEmpty(
					resourceName(metric.Name[len(d.config.NodePropertiesPrefix):]),
				),
			)
			continue
		}

		d.settings.Logger.Warn(
			"unexpected edge node metric",
			zap.String("name", metric.Name),
		)
	}
	return m
}

// hasPrefix reports whether name starts with prefix. An empty prefix matches
// nothing, so it turns that handling off.
func hasPrefix(name, prefix string) bool {
	return prefix != "" && strings.HasPrefix(name, prefix)
}

func resourceName(name string) string {
	return strings.Replace(strings.ToLower(name), " ", "_", -1)
}

func metricName(name string) string {
	return strings.Replace(strings.ToLower(name), "/", "_", -1)
}

func anyValue(value interface{}) pcommon.Value {
	switch t := value.(type) {
	case *sparkproto.Payload_Metric_IntValue:
		return pcommon.NewValueInt(int64(t.IntValue))
	case *sparkproto.Payload_Metric_LongValue:
		return pcommon.NewValueInt(int64(t.LongValue))
	case *sparkproto.Payload_Metric_FloatValue:
		return pcommon.NewValueDouble(float64(t.FloatValue))
	case *sparkproto.Payload_Metric_DoubleValue:
		return pcommon.NewValueDouble(t.DoubleValue)
	case *sparkproto.Payload_Metric_BooleanValue:
		return pcommon.NewValueBool(t.BooleanValue)
	case *sparkproto.Payload_Metric_StringValue:
		return pcommon.NewValueStr(t.StringValue)
	case *sparkproto.Payload_Metric_BytesValue:
		return pcommon.NewValueStr(string(t.BytesValue))

	case *sparkproto.Payload_Metric_DatasetValue,
		*sparkproto.Payload_Metric_TemplateValue,
		*sparkproto.Payload_Metric_ExtensionValue:
		break
	}
	return pcommon.NewValueStr(fmt.Sprintf("unsupported attribute type: %T", value))
}

func setNumberValue(point pmetric.NumberDataPoint, value interface{}) {
	switch t := value.(type) {
	case *sparkproto.Payload_Metric_IntValue:
		point.SetIntValue(int64(t.IntValue))
	case *sparkproto.Payload_Metric_LongValue:
		point.SetIntValue(int64(t.LongValue))
	case *sparkproto.Payload_Metric_FloatValue:
		point.SetDoubleValue(float64(t.FloatValue))
	case *sparkproto.Payload_Metric_DoubleValue:
		point.SetDoubleValue(t.DoubleValue)
	default:
		point.SetDoubleValue(math.NaN())
	}
}

func (d *sparkplugDecoder) flush(ctx context.Context) {
	if d.settings.Metrics == nil {
		return
	}
	for _, metrics := range d.snapshotMetrics() {
		if ctx.Err() != nil {
			return
		}
		if err := d.settings.Metrics.ConsumeMetrics(ctx, metrics); err != nil && !errors.Is(err, ctx.Err()) {
			d.settings.Logger.Error("failed to export Sparkplug metrics", zap.Error(err))
		}
	}
}

func (d *sparkplugDecoder) snapshotMetrics() []pmetric.Metrics {
	d.lock.Lock()
	defer d.lock.Unlock()

	var batches []pmetric.Metrics
	now := time.Now()
	nowTS := pcommon.NewTimestampFromTime(now)

	for groupID, groupState := range d.state.Items {
		for edgeNodeID, edgeNode := range groupState.Items {
			for deviceID, deviceNode := range edgeNode.Items {
				metrics := d.nodeToResource(groupID, edgeNodeID, edgeNode)
				rm := metrics.ResourceMetrics().At(0)

				ilm := rm.ScopeMetrics().AppendEmpty()

				rm.Resource().Attributes().PutStr(
					"device_id",
					string(deviceID),
				)

				ilm.Scope().SetName(d.config.ScopeName)

				metric := ilm.Metrics().AppendEmpty()
				metric.SetName("staleness")
				metric.SetUnit("s")
				metric.SetEmptyGauge()
				dp := metric.Gauge().DataPoints().AppendEmpty()
				dp.SetTimestamp(nowTS)
				dp.SetDoubleValue(now.Sub(*deviceNode.LastTime).Seconds())

				for _, metric := range deviceNode.Store.NameMap {

					if d.denyMetrics[metric.Name] {
						continue
					}

					if hasPrefix(metric.Name, d.config.DeviceControlPrefix) {
						continue
					}

					if hasPrefix(metric.Name, d.config.DevicePropertiesPrefix) {
						anyValue(metric.Value).CopyTo(
							rm.Resource().Attributes().PutEmpty(
								resourceName(metric.Name[len(d.config.DevicePropertiesPrefix):]),
							),
						)
						continue
					}

					name := metricName(strings.TrimPrefix(metric.Name, d.config.MetricNameTrimPrefix))
					if d.allowMetrics != nil && !d.allowMetrics[name] {
						continue
					}

					output := ilm.Metrics().AppendEmpty()
					output.SetName(name)
					output.SetEmptyGauge()

					dp := output.Gauge().DataPoints().AppendEmpty()
					dp.SetTimestamp(nowTS)
					dp.SetStartTimestamp(pcommon.Timestamp(deviceNode.BirthTime.UnixNano()))

					setNumberValue(dp, metric.Value)
				}

				batches = append(batches, metrics)
			}
		}
	}
	return batches
}
