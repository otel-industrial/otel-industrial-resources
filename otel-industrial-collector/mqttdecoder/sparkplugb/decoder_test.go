package sparkplugb

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/protobuf/proto"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug"
	sparkproto "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug/proto"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

type published struct {
	topic   string
	payload string
	retain  bool
}

type hostRecorder struct {
	mu   sync.Mutex
	msgs []published
}

func (h *hostRecorder) Publish(_ context.Context, topic string, payload []byte, retain bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.msgs = append(h.msgs, published{topic, string(payload), retain})
	return nil
}

type metricsSink struct {
	mu      sync.Mutex
	metrics []pmetric.Metrics
}

func (s *metricsSink) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }

func (s *metricsSink) ConsumeMetrics(_ context.Context, md pmetric.Metrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metrics = append(s.metrics, md)
	return nil
}

func (s *metricsSink) all() []pmetric.Metrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]pmetric.Metrics(nil), s.metrics...)
}

func newTestDecoder(t *testing.T, cfg *Config, next consumer.Metrics, logger *zap.Logger) decoder.Decoder {
	t.Helper()
	if logger == nil {
		logger = zap.NewNop()
	}
	d, err := NewFactory().Create(decoder.Settings{Logger: logger, Metrics: next}, cfg)
	require.NoError(t, err)
	return d
}

func msg(t *testing.T, topic sparkplug.Topic, p *sparkproto.Payload) transport.Message {
	t.Helper()
	b, err := proto.Marshal(p)
	require.NoError(t, err)
	return transport.Message{Topic: topic.String(), Payload: b}
}

func u64(v uint64) *uint64 { return &v }
func str(s string) *string { return &s }

func birthAndData(t *testing.T, d decoder.Decoder) {
	t.Helper()
	ctx := context.Background()
	now := uint64(time.Now().UnixMilli())
	require.NoError(t, d.Handle(ctx, msg(t, sparkplug.NewTopic("testgroup", sparkplug.NBIRTH, "testnode", ""), &sparkproto.Payload{
		Timestamp: &now, Seq: u64(0),
		Metrics: []*sparkproto.Payload_Metric{
			{Name: str("bdSeq"), Timestamp: &now, Value: &sparkproto.Payload_Metric_IntValue{IntValue: 0}},
			{Name: str("Node Properties/Description"), Timestamp: &now, Value: &sparkproto.Payload_Metric_StringValue{StringValue: "Test Node"}},
		},
	})))
	require.NoError(t, d.Handle(ctx, msg(t, sparkplug.NewTopic("testgroup", sparkplug.DBIRTH, "testnode", "testdevice"), &sparkproto.Payload{
		Timestamp: &now, Seq: u64(1),
		Metrics: []*sparkproto.Payload_Metric{
			{Name: str("temperature"), Alias: u64(7), Timestamp: &now, Value: &sparkproto.Payload_Metric_FloatValue{FloatValue: 25.0}},
			{Name: str("pressure"), Timestamp: &now, Value: &sparkproto.Payload_Metric_DoubleValue{DoubleValue: 1.5}},
		},
	})))
	later := now + 1
	// DDATA refers to temperature by its BIRTH alias only.
	require.NoError(t, d.Handle(ctx, msg(t, sparkplug.NewTopic("testgroup", sparkplug.DDATA, "testnode", "testdevice"), &sparkproto.Payload{
		Timestamp: &later, Seq: u64(2),
		Metrics: []*sparkproto.Payload_Metric{
			{Alias: u64(7), Timestamp: &later, Value: &sparkproto.Payload_Metric_FloatValue{FloatValue: 26.5}},
		},
	})))
}

func deviceMetrics(all []pmetric.Metrics) map[string]float64 {
	out := map[string]float64{}
	for _, md := range all {
		for i := 0; i < md.ResourceMetrics().Len(); i++ {
			rm := md.ResourceMetrics().At(i)
			gid, _ := rm.Resource().Attributes().Get("group_id")
			did, _ := rm.Resource().Attributes().Get("device_id")
			if gid.Str() != "testgroup" || did.Str() != "testdevice" {
				continue
			}
			for j := 0; j < rm.ScopeMetrics().Len(); j++ {
				ms := rm.ScopeMetrics().At(j).Metrics()
				for k := 0; k < ms.Len(); k++ {
					out[ms.At(k).Name()] = ms.At(k).Gauge().DataPoints().At(0).DoubleValue()
				}
			}
		}
	}
	return out
}

func TestTopicFilters(t *testing.T) {
	f := NewFactory()
	assert.Equal(t, []string{"spBv1.0/#"}, f.TopicFilters(f.CreateDefaultConfig()))
}

func TestStartPublishesState(t *testing.T) {
	h := &hostRecorder{}
	d := newTestDecoder(t, &Config{HostID: "primary", FlushInterval: time.Hour}, &metricsSink{}, nil)
	require.NoError(t, d.Start(context.Background(), h))
	defer func() { require.NoError(t, d.Shutdown(context.Background())) }()
	assert.Equal(t, []published{{"STATE/primary", "ONLINE", true}}, h.msgs)
}

func TestStartWithoutHostIDPublishesNothing(t *testing.T) {
	h := &hostRecorder{}
	d := newTestDecoder(t, &Config{FlushInterval: time.Hour}, &metricsSink{}, nil)
	require.NoError(t, d.Start(context.Background(), h))
	defer func() { require.NoError(t, d.Shutdown(context.Background())) }()
	assert.Empty(t, h.msgs)
}

func TestFlushExportsLatestDeviceValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &metricsSink{}
		d := newTestDecoder(t, &Config{FlushInterval: 10 * time.Second}, sink, nil)
		require.NoError(t, d.Start(t.Context(), &hostRecorder{}))
		birthAndData(t, d)

		time.Sleep(9 * time.Second)
		synctest.Wait()
		assert.Empty(t, sink.all(), "flushed before the configured interval")

		time.Sleep(time.Second)
		synctest.Wait()
		got := deviceMetrics(sink.all())
		assert.InDelta(t, 26.5, got["temperature"], 0.01)
		assert.InDelta(t, 1.5, got["pressure"], 0.01)
		require.NoError(t, d.Shutdown(t.Context()))
	})
}

func TestMetricsAllowlist(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &metricsSink{}
		d := newTestDecoder(t, &Config{FlushInterval: time.Second, Metrics: []string{"pressure"}}, sink, nil)
		require.NoError(t, d.Start(t.Context(), &hostRecorder{}))
		birthAndData(t, d)
		time.Sleep(time.Second)
		synctest.Wait()
		got := deviceMetrics(sink.all())
		assert.Contains(t, got, "pressure")
		assert.NotContains(t, got, "temperature")
		require.NoError(t, d.Shutdown(t.Context()))
	})
}

func TestHandleRejectsUnparseableMessagesPermanently(t *testing.T) {
	d := newTestDecoder(t, &Config{FlushInterval: time.Hour}, &metricsSink{}, nil)
	for name, m := range map[string]transport.Message{
		"not sparkplug":   {Topic: "STATE/primary", Payload: []byte("ONLINE")},
		"bad topic":       {Topic: "spBv1.0/onlygroup", Payload: nil},
		"bad payload":     {Topic: "spBv1.0/g/NDATA/n", Payload: []byte{0xff, 0xff}},
		"command message": {Topic: "spBv1.0/g/NCMD/n", Payload: nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := d.Handle(context.Background(), m)
			require.Error(t, err)
			assert.True(t, consumererror.IsPermanent(err))
		})
	}
}

func TestDataBeforeBirthNeedsRebirth(t *testing.T) {
	d := newTestDecoder(t, &Config{FlushInterval: time.Hour}, &metricsSink{}, nil)
	err := d.Handle(context.Background(), msg(t, sparkplug.NewTopic("g", sparkplug.DDATA, "n", "dev"), &sparkproto.Payload{
		Metrics: []*sparkproto.Payload_Metric{{Alias: u64(3), Value: &sparkproto.Payload_Metric_IntValue{IntValue: 1}}},
	}))
	require.Error(t, err)
	assert.True(t, consumererror.IsPermanent(err))
}

func TestFlushLoopHandlesBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		core, logs := observer.New(zap.ErrorLevel)
		queueErr := errors.New("queue unavailable")
		var attempts atomic.Int32
		sink, err := consumer.NewMetrics(func(ctx context.Context, _ pmetric.Metrics) error {
			if attempts.Add(1) == 1 {
				return queueErr
			}
			<-ctx.Done()
			return ctx.Err()
		})
		require.NoError(t, err)
		d := newTestDecoder(t, &Config{FlushInterval: 30 * time.Second}, sink, zap.New(core))
		require.NoError(t, d.Start(t.Context(), &hostRecorder{}))
		birth := msg(t, sparkplug.NewTopic("group", sparkplug.DBIRTH, "node", "device"), &sparkproto.Payload{})
		require.NoError(t, d.Handle(t.Context(), birth))

		synctest.Wait()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 1, attempts.Load())
		require.Len(t, logs.All(), 1)
		require.Equal(t, queueErr.Error(), logs.All()[0].ContextMap()["error"])

		time.Sleep(30 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 2, attempts.Load())
		handled := make(chan error, 1)
		go func() { handled <- d.Handle(t.Context(), birth) }()
		select {
		case err := <-handled:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("blocked export prevented MQTT ingestion")
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.NoError(t, d.Shutdown(ctx))
		time.Sleep(30 * time.Second)
		require.EqualValues(t, 2, attempts.Load())
	})
}

func TestCreateRejectsWrongConfigType(t *testing.T) {
	_, err := NewFactory().Create(decoder.Settings{Logger: zap.NewNop()}, struct{}{})
	assert.Error(t, err)
}

func TestValidate(t *testing.T) {
	assert.NoError(t, (&Config{FlushInterval: time.Second}).Validate())
	assert.Error(t, (&Config{}).Validate())
}
