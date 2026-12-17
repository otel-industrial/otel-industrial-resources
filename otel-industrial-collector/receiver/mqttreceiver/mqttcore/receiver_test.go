// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

// externalBroker stands in for EMQX or any other broker in client mode.
func externalBroker(t *testing.T) (*mqtt.Server, string) {
	t.Helper()
	addr := freePort(t)
	s := mqtt.New(&mqtt.Options{InlineClient: true})
	require.NoError(t, s.AddHook(new(auth.AllowHook), nil))
	require.NoError(t, s.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	require.NoError(t, s.Serve())
	t.Cleanup(func() { _ = s.Close() })
	return s, addr
}

type host struct {
	component.Host
	ext map[component.ID]component.Component
}

func (h host) GetExtensions() map[component.ID]component.Component { return h.ext }

// logsUnmarshaler stands in for a contrib encoding extension such as
// jsonlogencodingextension, which sees only the payload.
type logsUnmarshaler struct {
	component.StartFunc
	component.ShutdownFunc
	badCalls atomic.Int32
}

func (u *logsUnmarshaler) UnmarshalLogs(b []byte) (plog.Logs, error) {
	if string(b) == "bad" {
		u.badCalls.Add(1)
		return plog.Logs{}, errors.New("bad payload")
	}
	ld := plog.NewLogs()
	ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr(string(b))
	return ld, nil
}

// topicDecoder stands in for an OTel Industrial encoding extension that
// implements the contrib message decoder interfaces and reads the MQTT topic
// from message metadata.
type topicDecoder struct {
	component.StartFunc
	component.ShutdownFunc
}

var (
	_ encoding.LogsMessageDecoderExtension    = topicDecoder{}
	_ encoding.MetricsMessageDecoderExtension = topicDecoder{}
)

func messageTopic(opts []encoding.MessageDecodeOption) string {
	cfg, err := encoding.NewDecodeConfig(opts...)
	if err != nil {
		return ""
	}
	if v := cfg.MessageMetadata.Get(MetadataTopic); len(v) > 0 {
		return v[0]
	}
	return ""
}

func (topicDecoder) DecodeLogs(_ context.Context, b []byte, opts ...encoding.MessageDecodeOption) (plog.Logs, error) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr(string(b))
	lr.Attributes().PutStr("topic", messageTopic(opts))
	return ld, nil
}

func (topicDecoder) DecodeMetrics(_ context.Context, _ []byte, opts ...encoding.MessageDecodeOption) (pmetric.Metrics, error) {
	m := pmetric.NewMetrics()
	g := m.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	g.SetName(messageTopic(opts))
	g.SetEmptyGauge().DataPoints().AppendEmpty().SetIntValue(1)
	return m, nil
}

// metadataLogs records log bodies and the client metadata seen in context.
type metadataLogs struct {
	mu     sync.Mutex
	bodies []string
	topics []string
	attrs  []string
}

func (m *metadataLogs) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }

func (m *metadataLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lr := ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	m.bodies = append(m.bodies, lr.Body().Str())
	if v := client.FromContext(ctx).Metadata.Get(MetadataTopic); len(v) > 0 {
		m.topics = append(m.topics, v[0])
	}
	if a, ok := lr.Attributes().Get("topic"); ok {
		m.attrs = append(m.attrs, a.Str())
	}
	return nil
}

func (m *metadataLogs) snapshot() (bodies, topics, attrs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...), append([]string(nil), m.topics...), append([]string(nil), m.attrs...)
}

func clientConfig(addr string, ext component.ID) *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.Mode = ModeClient
	cfg.Client.Endpoint = "mqtt://" + addr
	cfg.Client.ClientID = "otelcol-test"
	cfg.Topics = []string{"plant/#"}
	cfg.Encoding = ext.String()
	return cfg
}

func startLogs(t *testing.T, cfg *Config, h component.Host, next consumer.Logs) component.Component {
	t.Helper()
	require.NoError(t, cfg.Validate())
	r, err := NewFactoryWithOptions().CreateLogs(context.Background(), receivertest.NewNopSettings(component.MustNewType(typeStr)), cfg, next)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), h))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })
	return r
}

// publishUntil publishes probe messages until the receiver has subscribed.
func publishUntil(t *testing.T, s *mqtt.Server, cond func() bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		_ = s.Publish("plant/probe", []byte("probe"), false, 1)
		return cond()
	}, 5*time.Second, 50*time.Millisecond)
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func TestClientModeWithContribEncodingExtension(t *testing.T) {
	s, addr := externalBroker(t)
	extID := component.MustNewID("json_log_encoding")
	sink := &metadataLogs{}
	startLogs(t, clientConfig(addr, extID), host{ext: map[component.ID]component.Component{extID: &logsUnmarshaler{}}}, sink)
	publishUntil(t, s, func() bool { b, _, _ := sink.snapshot(); return len(b) > 0 })

	require.NoError(t, s.Publish("plant/line1/logs", []byte(`{"msg":"started"}`), false, 1))
	require.Eventually(t, func() bool { b, _, _ := sink.snapshot(); return contains(b, `{"msg":"started"}`) }, 5*time.Second, 10*time.Millisecond)
	_, topics, _ := sink.snapshot()
	assert.True(t, contains(topics, "plant/line1/logs"), "topic not in client metadata: %v", topics)
}

func TestClientModeWithMetadataAwareEncoding(t *testing.T) {
	s, addr := externalBroker(t)
	extID := component.MustNewID("uns_encoding")
	sink := &metadataLogs{}
	startLogs(t, clientConfig(addr, extID), host{ext: map[component.ID]component.Component{extID: topicDecoder{}}}, sink)
	publishUntil(t, s, func() bool { b, _, _ := sink.snapshot(); return len(b) > 0 })

	require.NoError(t, s.Publish("plant/line2/logs", []byte("x"), false, 1))
	require.Eventually(t, func() bool { _, _, a := sink.snapshot(); return contains(a, "plant/line2/logs") }, 5*time.Second, 10*time.Millisecond)
}

func TestMetricsWithMetadataAwareEncoding(t *testing.T) {
	s, addr := externalBroker(t)
	extID := component.MustNewID("uns_encoding")
	sink := &consumertest.MetricsSink{}
	cfg := clientConfig(addr, extID)
	r, err := NewFactoryWithOptions().CreateMetrics(context.Background(), receivertest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), host{ext: map[component.ID]component.Component{extID: topicDecoder{}}}))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })

	require.Eventually(t, func() bool {
		_ = s.Publish("plant/line3/temp", []byte("1"), false, 1)
		for _, m := range sink.AllMetrics() {
			if m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Name() == "plant/line3/temp" {
				return true
			}
		}
		return false
	}, 5*time.Second, 50*time.Millisecond)
}

func TestUndecodablePayloadIsDroppedNotRedelivered(t *testing.T) {
	s, addr := externalBroker(t)
	extID := component.MustNewID("json_log_encoding")
	ext := &logsUnmarshaler{}
	h := host{ext: map[component.ID]component.Component{extID: ext}}
	set := receivertest.NewNopSettings(component.MustNewType(typeStr))

	sink := &metadataLogs{}
	r, err := NewFactoryWithOptions().CreateLogs(context.Background(), set, clientConfig(addr, extID), sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), h))
	publishUntil(t, s, func() bool { b, _, _ := sink.snapshot(); return len(b) > 0 })

	require.NoError(t, s.Publish("plant/bad", []byte("bad"), false, 1))
	require.NoError(t, s.Publish("plant/good", []byte("good"), false, 1))
	require.Eventually(t, func() bool { b, _, _ := sink.snapshot(); return contains(b, "good") }, 5*time.Second, 10*time.Millisecond)
	require.EqualValues(t, 1, ext.badCalls.Load())
	// Shut down only after the broker has every acknowledgement, so the test
	// measures the receiver's decision and not acks lost in the disconnect.
	require.Eventually(t, func() bool {
		cl, ok := s.Clients.Get("otelcol-test")
		return ok && cl.State.Inflight.Len() == 0
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, r.Shutdown(context.Background()))

	// Resume the same session. An unacknowledged message would be resent now.
	sink2 := &metadataLogs{}
	r2, err := NewFactoryWithOptions().CreateLogs(context.Background(), set, clientConfig(addr, extID), sink2)
	require.NoError(t, err)
	require.NoError(t, r2.Start(context.Background(), h))
	t.Cleanup(func() { require.NoError(t, r2.Shutdown(context.Background())) })
	publishUntil(t, s, func() bool { b, _, _ := sink2.snapshot(); return len(b) > 0 })
	require.Never(t, func() bool { return ext.badCalls.Load() > 1 }, 300*time.Millisecond, 20*time.Millisecond)
}

func TestStartFailsWithoutEncodingExtension(t *testing.T) {
	_, addr := externalBroker(t)
	extID := component.MustNewID("json_log_encoding")
	r, err := NewFactoryWithOptions().CreateLogs(context.Background(), receivertest.NewNopSettings(component.MustNewType(typeStr)), clientConfig(addr, extID), consumertest.NewNop())
	require.NoError(t, err)
	assert.ErrorContains(t, r.Start(context.Background(), host{}), "not found")
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestStartFailsWhenExtensionCannotDecodeSignal(t *testing.T) {
	_, addr := externalBroker(t)
	extID := component.MustNewID("json_log_encoding")
	cfg := clientConfig(addr, extID)
	r, err := NewFactoryWithOptions().CreateMetrics(context.Background(), receivertest.NewNopSettings(component.MustNewType(typeStr)), cfg, consumertest.NewNop())
	require.NoError(t, err)
	err = r.Start(context.Background(), host{ext: map[component.ID]component.Component{extID: &logsUnmarshaler{}}})
	assert.ErrorContains(t, err, "metrics")
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestLogsAndMetricsShareOneReceiver(t *testing.T) {
	cfg := decoderConfig(t, "fake")
	set := receivertest.NewNopSettings(component.MustNewType(typeStr))
	f := NewFactoryWithOptions(WithAdditionalDecoders(newFake("fake", "f")))
	mr, err := f.CreateMetrics(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	lr, err := f.CreateLogs(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.Same(t, mr, lr)

	require.NoError(t, mr.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, lr.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, mr.Shutdown(context.Background()))
	require.NoError(t, lr.Shutdown(context.Background()))
	// A fresh receiver can bind the same endpoint once both are shut down.
	r, err := f.CreateMetrics(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotSame(t, mr, r)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, r.Shutdown(context.Background()))
}

// lifecycleDecoder records client lifecycle events from the broker transport.
type lifecycleDecoder struct {
	mu     sync.Mutex
	events []string
}

func (d *lifecycleDecoder) Start(context.Context, decoder.Host) error       { return nil }
func (d *lifecycleDecoder) Handle(context.Context, transport.Message) error { return nil }
func (d *lifecycleDecoder) Shutdown(context.Context) error                  { return nil }
func (d *lifecycleDecoder) ClientConnected(id string)                       { d.add("up:" + id) }
func (d *lifecycleDecoder) ClientDisconnected(id string)                    { d.add("down:" + id) }
func (d *lifecycleDecoder) add(e string)                                    { d.mu.Lock(); d.events = append(d.events, e); d.mu.Unlock() }
func (d *lifecycleDecoder) all() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.events...)
}

// lifecycleFactory hands out the decoder of the running test.
type lifecycleFactory struct{ d *lifecycleDecoder }

func (lifecycleFactory) Type() string              { return "test_lifecycle" }
func (lifecycleFactory) CreateDefaultConfig() any  { return &struct{}{} }
func (lifecycleFactory) TopicFilters(any) []string { return []string{"#"} }
func (f lifecycleFactory) Create(decoder.Settings, any) (decoder.Decoder, error) {
	return f.d, nil
}

func TestEmptyModeIsClient(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.Mode = ""
	r := newReceiver(receivertest.NewNopSettings(component.MustNewType(typeStr)), cfg, nil, func() {})
	assert.Equal(t, ModeClient, r.mode())
}

func TestBrokerModeReportsLifecycleToDecoder(t *testing.T) {
	d := &lifecycleDecoder{}
	cfg := createDefaultConfig().(*Config)
	cfg.Mode = ModeBroker
	cfg.Broker.AddrConfig.Endpoint = freePort(t)
	cfg.Decoder = &DecoderConfig{Type: "test_lifecycle"}
	r, err := NewFactoryWithOptions(WithAdditionalDecoders(lifecycleFactory{d: d})).CreateMetrics(context.Background(), receivertest.NewNopSettings(component.MustNewType(typeStr)), cfg, consumertest.NewNop())
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	defer func() { require.NoError(t, r.Shutdown(context.Background())) }()

	c := connectClient(t, cfg.Broker.AddrConfig.Endpoint, "edge-1")
	require.NoError(t, c.Disconnect(&paho.Disconnect{ReasonCode: 0}))
	require.Eventually(t, func() bool { return len(d.all()) == 2 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, []string{"up:edge-1", "down:edge-1"}, d.all())
}

// connectClient opens a plain MQTT v5 connection, retrying until the broker
// listens.
func connectClient(t *testing.T, addr, id string) *paho.Client {
	t.Helper()
	var c *paho.Client
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return false
		}
		c = paho.NewClient(paho.ClientConfig{Conn: conn})
		ack, err := c.Connect(context.Background(), &paho.Connect{ClientID: id, KeepAlive: 30, CleanStart: true})
		return err == nil && ack.ReasonCode == 0
	}, 5*time.Second, 50*time.Millisecond)
	return c
}
