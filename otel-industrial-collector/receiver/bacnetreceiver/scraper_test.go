package bacnetreceiver

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/apdu"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/scraper/scrapererror"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/industrialscraper"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/metadata"
)

func testConfig(endpoint string) *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = endpoint
	cfg.DeviceInstance = 1234
	cfg.RequestTimeout = 500 * time.Millisecond
	cfg.Objects = []ObjectConfig{
		{Type: "analog-input", Instance: 1, Name: "supply_temp"},
		{Type: "binary-value", Instance: 1},
		{Type: "multi-state-value", Instance: 1},
	}
	return cfg
}

// gauge returns the data points of one metric.
func gauge(t *testing.T, md pmetric.Metrics, name string) pmetric.NumberDataPointSlice {
	t.Helper()
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		if ms.At(i).Name() == name {
			return ms.At(i).Gauge().DataPoints()
		}
	}
	t.Fatalf("metric %s not found", name)
	return pmetric.NumberDataPointSlice{}
}

// TestScrapeAgainstDevice scrapes AI-1 (-7.5 degrees-celsius, out of service),
// BV-1 (inactive) and MSV-1 (state 3) of the shared fixture.
func TestScrapeAgainstDevice(t *testing.T) {
	cfg := testConfig(startDevice(t, "127.0.0.1:0").Addr())
	s := newScraper(cfg, receivertest.NewNopSettings(metadata.Type))
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })

	md, err := s.scrape(context.Background())
	require.NoError(t, err)

	res := md.ResourceMetrics().At(0).Resource().Attributes()
	addr, _ := res.Get("bacnet.device.address")
	assert.Equal(t, cfg.Endpoint, addr.Str())
	inst, _ := res.Get("bacnet.device.instance")
	assert.Equal(t, int64(1234), inst.Int())

	assert.Equal(t, int64(1), gauge(t, md, "bacnet.device.up").At(0).IntValue())

	values := gauge(t, md, "bacnet.object.value")
	require.Equal(t, 3, values.Len())
	ai := values.At(0)
	assert.InDelta(t, -7.5, ai.DoubleValue(), 1e-6)
	typ, _ := ai.Attributes().Get("bacnet.object.type")
	assert.Equal(t, "analog-input", typ.Str())
	units, _ := ai.Attributes().Get("bacnet.units")
	assert.Equal(t, "degrees-celsius", units.Str())
	name, _ := ai.Attributes().Get("bacnet.object.name")
	assert.Equal(t, "supply_temp", name.Str())
	assert.InDelta(t, 0, values.At(1).DoubleValue(), 1e-9)
	assert.InDelta(t, 3, values.At(2).DoubleValue(), 1e-9)

	status := gauge(t, md, "bacnet.object.status")
	require.Equal(t, 12, status.Len()) // 3 objects x 4 flags
	flags := map[string]int64{}
	for i := 0; i < status.Len(); i++ {
		dp := status.At(i)
		flag, _ := dp.Attributes().Get("bacnet.status_flag")
		typ, _ := dp.Attributes().Get("bacnet.object.type")
		flags[typ.Str()+"/"+flag.Str()] = dp.IntValue()
	}
	assert.Equal(t, int64(1), flags["analog-input/out_of_service"])
	assert.Equal(t, int64(0), flags["analog-input/fault"])
	assert.Equal(t, int64(0), flags["binary-value/out_of_service"])
}

func TestScrapeUnknownObjectSkipsOnlyThatObject(t *testing.T) {
	cfg := testConfig(startDevice(t, "127.0.0.1:0").Addr())
	cfg.Objects = append(cfg.Objects, ObjectConfig{Type: "analog-value", Instance: 99})
	s := newScraper(cfg, receivertest.NewNopSettings(metadata.Type))
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })

	md, err := s.scrape(context.Background())
	require.Error(t, err)
	assert.True(t, scrapererror.IsPartialScrapeError(err))
	assert.Equal(t, 3, gauge(t, md, "bacnet.object.value").Len())
	assert.Equal(t, int64(1), gauge(t, md, "bacnet.device.up").At(0).IntValue())
}

func TestScrapeDeviceDown(t *testing.T) {
	cfg := testConfig("127.0.0.1:9") // discard port, nothing answers
	cfg.Objects = cfg.Objects[:1]
	s := newScraper(cfg, receivertest.NewNopSettings(metadata.Type))
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })

	md, err := s.scrape(context.Background())
	require.Error(t, err)
	assert.True(t, scrapererror.IsPartialScrapeError(err))
	assert.Equal(t, int64(0), gauge(t, md, "bacnet.device.up").At(0).IntValue())
}

// fakeClient fails every read with a transport error while dead is set.
type fakeClient struct {
	dead     bool
	connects int
	closes   int
	reads    int
}

func (f *fakeClient) Connect(context.Context) error { f.connects++; return nil }
func (f *fakeClient) Close(context.Context) error   { f.closes++; return nil }
func (f *fakeClient) ReadObjects(_ context.Context, objs []ObjectConfig) ([]objectResult, error) {
	f.reads++
	if f.dead {
		return nil, apdu.ErrAPDUTimeout
	}
	return make([]objectResult, len(objs)), nil
}

// fakeClock is a clock the test moves by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// scrapeUp runs one scrape and returns bacnet.device.up.
func scrapeUp(t *testing.T, s *bacnetScraper) int64 {
	t.Helper()
	md, _ := s.scrape(context.Background())
	return gauge(t, md, "bacnet.device.up").At(0).IntValue()
}

// A device that stops answering is not polled again until the
// reconnect_on_failure backoff has passed, and the socket is kept.
func TestScrapeDeadDeviceBacksOff(t *testing.T) {
	cfg := testConfig("127.0.0.1:47808")
	cfg.ReconnectOnFailure.InitialInterval = 10 * time.Second
	cfg.ReconnectOnFailure.MaxInterval = 40 * time.Second
	cfg.ReconnectOnFailure.Multiplier = 2
	cfg.ReconnectOnFailure.RandomizationFactor = 0
	clk := &fakeClock{now: time.Unix(1_000_000, 0)}
	f := &fakeClient{dead: true}
	s := newScraperWithClient(cfg, receivertest.NewNopSettings(metadata.Type), f, industrialscraper.WithClock(clk.Now))

	md, err := s.scrape(context.Background())
	require.Error(t, err)
	assert.True(t, scrapererror.IsPartialScrapeError(err))
	// PartialScrapeError does not unwrap, so match on the message.
	assert.Contains(t, err.Error(), apdu.ErrAPDUTimeout.Error())
	assert.Equal(t, int64(0), gauge(t, md, "bacnet.device.up").At(0).IntValue())
	assert.Equal(t, 1, f.reads)

	// Inside the 10s window: not polled, still down.
	clk.Advance(9 * time.Second)
	assert.Equal(t, int64(0), scrapeUp(t, s))
	assert.Equal(t, 1, f.reads, "no read inside the backoff window")

	// Past it: polled once, still dead, so the window grows to 20s.
	clk.Advance(time.Second)
	assert.Equal(t, int64(0), scrapeUp(t, s))
	assert.Equal(t, 2, f.reads)
	clk.Advance(19 * time.Second)
	assert.Equal(t, int64(0), scrapeUp(t, s))
	assert.Equal(t, 2, f.reads, "no read inside the grown window")

	// The device comes back and the next poll after the window reads it.
	f.dead = false
	clk.Advance(time.Second)
	assert.Equal(t, int64(1), scrapeUp(t, s))
	assert.Equal(t, 3, f.reads)
	assert.Equal(t, 1, f.connects, "the socket is kept, so there is no reconnect")
	assert.Equal(t, 0, f.closes)
}

// With the backoff disabled, a dead device is polled on every collection
// interval, and recovers on the first poll it answers.
func TestScrapeDeadDeviceNoBackoff(t *testing.T) {
	cfg := testConfig("127.0.0.1:47808")
	cfg.ReconnectOnFailure.Enabled = false
	f := &fakeClient{dead: true}
	s := newScraperWithClient(cfg, receivertest.NewNopSettings(metadata.Type), f)

	assert.Equal(t, int64(0), scrapeUp(t, s))
	assert.Equal(t, int64(0), scrapeUp(t, s))
	assert.Equal(t, 2, f.reads)

	f.dead = false
	assert.Equal(t, int64(1), scrapeUp(t, s))
	assert.Equal(t, 3, f.reads)
	assert.Equal(t, 1, f.connects)
	assert.Equal(t, 0, f.closes)
}

func TestReceiverLifecycle(t *testing.T) {
	cfg := testConfig(startDevice(t, "127.0.0.1:0").Addr())
	cfg.CollectionInterval = 50 * time.Millisecond
	sink := new(consumertest.MetricsSink)
	r, err := NewFactory().CreateMetrics(context.Background(), receivertest.NewNopSettings(metadata.Type), cfg, sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	// A dead device also produces metrics (bacnet.device.up = 0), so wait for
	// an up value of 1 specifically.
	require.Eventually(t, func() bool {
		for _, md := range sink.AllMetrics() {
			rms := md.ResourceMetrics()
			for i := 0; i < rms.Len(); i++ {
				sms := rms.At(i).ScopeMetrics()
				for j := 0; j < sms.Len(); j++ {
					ms := sms.At(j).Metrics()
					for k := 0; k < ms.Len(); k++ {
						m := ms.At(k)
						if m.Name() != "bacnet.device.up" || m.Gauge().DataPoints().Len() == 0 {
							continue
						}
						if m.Gauge().DataPoints().At(0).IntValue() == 1 {
							return true
						}
					}
				}
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, r.Shutdown(context.Background()))
}
