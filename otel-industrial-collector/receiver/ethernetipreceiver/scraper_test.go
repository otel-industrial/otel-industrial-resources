package ethernetipreceiver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/scraper/scrapererror"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/industrialscraper"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/ethernetipreceiver/internal/metadata"
)

// fakeCIPClient lets tests control connection and read behavior without a real PLC.
type fakeCIPClient struct {
	connectErr       error
	connected        bool
	pingErr          error
	readValues       map[string]float64
	readErrs         map[string]error
	disconnectCalled bool
	connects         int
	// onRead, if set, runs after each ReadTag call.
	onRead func(tagName string)

	identity      deviceIdentity
	identityErr   error
	identityReads int
}

func (f *fakeCIPClient) Identity() (deviceIdentity, error) {
	f.identityReads++
	return f.identity, f.identityErr
}

func (f *fakeCIPClient) Connect() error {
	f.connects++
	if f.connectErr != nil {
		f.connected = false
		return f.connectErr
	}
	f.connected = true
	return nil
}

func (f *fakeCIPClient) Disconnect() error {
	f.connected = false
	f.disconnectCalled = true
	return nil
}

// Ping mirrors the real client: succeeds only while connected, or if a
// pingErr override is set (to simulate a drop between scrapes).
func (f *fakeCIPClient) Ping() error {
	if f.pingErr != nil {
		f.connected = false
		return f.pingErr
	}
	if !f.connected {
		return errors.New("not connected")
	}
	return nil
}

func (f *fakeCIPClient) ReadTag(tagName string) (float64, error) {
	if f.onRead != nil {
		defer f.onRead(tagName)
	}
	if err, ok := f.readErrs[tagName]; ok {
		return 0, err
	}
	return f.readValues[tagName], nil
}

func newTestScraper(t *testing.T, client cipClient, tags []string) *ethernetipScraper {
	t.Helper()

	cfg := createDefaultConfig().(*Config)
	cfg.Host = "127.0.0.1"
	cfg.Port = 44818
	cfg.Tags = tags

	settings := receivertest.NewNopSettings(metadata.Type)

	return newScraperWithClient(cfg, settings, client)
}

func TestScrapeAllTagsSucceed(t *testing.T) {
	client := &fakeCIPClient{
		readValues: map[string]float64{"TagA": 1.5, "TagB": 2.5},
	}
	s := newTestScraper(t, client, []string{"TagA", "TagB"})

	timeNow = func() time.Time { return time.Unix(0, 0) }
	defer func() { timeNow = time.Now }()

	metrics, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, metrics.ResourceMetrics().Len())
	assert.True(t, client.connected)
}

func TestScrapeOneTagFailsOthersSucceed(t *testing.T) {
	client := &fakeCIPClient{
		readValues: map[string]float64{"TagA": 1.5},
		readErrs:   map[string]error{"TagB": errors.New("tag not found")},
	}
	s := newTestScraper(t, client, []string{"TagA", "TagB"})

	metrics, err := s.scrape(context.Background())
	requirePartial(t, err, 1)
	assert.ErrorContains(t, err, `tag "TagB": tag not found`)
	assert.Equal(t, []float64{1.5}, gaugePoints(metrics, "ethernetip.tag.value"))
	assert.Equal(t, []float64{1}, gaugePoints(metrics, "ethernetip.device.up"),
		"device.up means the device answered, so a failed tag leaves it at 1")
}

// An unreachable device still emits ethernetip.device.up = 0, with every tag
// counted as failed, and later scrapes back off instead of redialing.
func TestScrapeDeviceDownSkipsTags(t *testing.T) {
	client := &fakeCIPClient{connectErr: errors.New("connection refused")}
	s := newTestScraper(t, client, []string{"TagA", "TagB"})

	metrics, err := s.scrape(context.Background())
	requirePartial(t, err, 2)
	assert.ErrorContains(t, err, "device unreachable: connection refused")
	// A partial (not plain) error makes the controller still emit device.up = 0.
	assert.Equal(t, []float64{0}, gaugePoints(metrics, "ethernetip.device.up"))
	assert.Empty(t, gaugePoints(metrics, "ethernetip.tag.value"))
	assert.False(t, client.connected)

	_, err = s.scrape(context.Background())
	requirePartial(t, err, 2)
	assert.ErrorContains(t, err, industrialscraper.ErrBackingOff.Error())
	assert.Equal(t, 1, client.connects, "no redial inside the backoff window")
}

func TestScrapeDetectsMidRunDrop(t *testing.T) {
	client := &fakeCIPClient{readValues: map[string]float64{"TagA": 1}}
	s := newTestScraper(t, client, []string{"TagA"})
	_, err := s.scrape(context.Background())
	require.NoError(t, err)

	// The socket drops between scrapes, and the device is fully dead.
	client.pingErr = errors.New("connection reset")
	client.connectErr = errors.New("connection refused")

	metrics, err := s.scrape(context.Background())
	requirePartial(t, err, 1)
	assert.Equal(t, []float64{0}, gaugePoints(metrics, "ethernetip.device.up"))
	assert.True(t, client.disconnectCalled, "the dead connection is closed before redialing")
}

// Polls to one device are serialized process-wide.
func TestScrapeWaitsForDeviceLimiter(t *testing.T) {
	client := &fakeCIPClient{}
	s := newTestScraper(t, client, []string{"TagA"})
	s.cfg.Host = "limiter-test.invalid"
	s.lim = industrialscraper.DeviceLimiter(s.endpoint())

	require.NoError(t, s.lim.Acquire(context.Background()))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := s.scrape(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, 0, client.connects)
	s.lim.Release()
}

func TestScrapeStopsAtDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var read []string
	client := &fakeCIPClient{
		connected:  true,
		readValues: map[string]float64{"TagA": 1, "TagB": 2, "TagC": 3},
		onRead: func(tagName string) {
			read = append(read, tagName)
			cancel() // the scrape deadline expires after the first tag
		},
	}
	s := newTestScraper(t, client, []string{"TagA", "TagB", "TagC"})

	metrics, err := s.scrape(ctx)
	requirePartial(t, err, 2)
	// PartialScrapeError does not unwrap, so check the message.
	assert.ErrorContains(t, err, `scrape stopped before tag "TagB": `+context.Canceled.Error())
	assert.Equal(t, []string{"TagA"}, read)
	assert.Equal(t, []float64{1}, gaugePoints(metrics, "ethernetip.tag.value"),
		"values read before the deadline are still emitted")
	assert.Equal(t, []float64{1}, gaugePoints(metrics, "ethernetip.device.up"))
}

func TestScrapeCountsEveryFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := &fakeCIPClient{
		connected:  true,
		readValues: map[string]float64{"TagA": 1},
		readErrs:   map[string]error{"TagB": errors.New("unsupported type")},
		onRead: func(tagName string) {
			if tagName == "TagB" {
				cancel()
			}
		},
	}
	s := newTestScraper(t, client, []string{"TagA", "TagB", "TagC", "TagD"})

	// TagB fails, then the deadline skips TagC and TagD.
	_, err := s.scrape(ctx)
	requirePartial(t, err, 3)
	assert.ErrorContains(t, err, `tag "TagB": unsupported type`)
	assert.ErrorContains(t, err, `scrape stopped before tag "TagC"`)
}

func TestNewScraperUsesRequestTimeout(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.Host = "127.0.0.1"
	cfg.RequestTimeout = 750 * time.Millisecond
	cfg.Timeout = 30 * time.Second

	s := newScraper(cfg, receivertest.NewNopSettings(metadata.Type))
	assert.Equal(t, 750*time.Millisecond, s.client.(*gologixClient).client.SocketTimeout)
}

func TestShutdownDisconnects(t *testing.T) {
	client := &fakeCIPClient{}
	s := newTestScraper(t, client, []string{"TagA"})
	_, err := s.scrape(context.Background())
	require.NoError(t, err)

	require.NoError(t, s.shutdown(context.Background()))
	assert.True(t, client.disconnectCalled)
}

func TestEmitSetsDeviceNameWhenConfigured(t *testing.T) {
	client := &fakeCIPClient{connected: true, readValues: map[string]float64{"TagA": 1}}
	s := newTestScraper(t, client, []string{"TagA"})
	s.cfg.DeviceName = "line1-plc"

	metrics, err := s.scrape(context.Background())
	require.NoError(t, err)
	rm := metrics.ResourceMetrics().At(0)
	name, ok := rm.Resource().Attributes().Get("ethernetip.device.name")
	require.True(t, ok)
	assert.Equal(t, "line1-plc", name.Str())
}

func TestEmitOmitsDeviceNameWhenNotConfigured(t *testing.T) {
	client := &fakeCIPClient{connected: true, readValues: map[string]float64{"TagA": 1}}
	s := newTestScraper(t, client, []string{"TagA"})

	metrics, err := s.scrape(context.Background())
	require.NoError(t, err)
	rm := metrics.ResourceMetrics().At(0)
	_, ok := rm.Resource().Attributes().Get("ethernetip.device.name")
	assert.False(t, ok)
}

var testIdentity = deviceIdentity{
	Manufacturer: "Rockwell Automation/Allen-Bradley",
	ProductCode:  "166",
	ProductName:  "1769-L33ER",
	Revision:     "33.11",
	SerialNumber: "00C0FFEE",
}

// newIdentityScraper returns a scraper with identity enabled, a logger the
// test can inspect, and a clock the test moves.
func newIdentityScraper(t *testing.T, client *fakeCIPClient) (*ethernetipScraper, *observer.ObservedLogs, *time.Time) {
	t.Helper()
	s := newTestScraper(t, client, []string{"TagA"})
	s.cfg.Identity = IdentityConfig{Enabled: true, Interval: time.Hour}
	core, logs := observer.New(zap.WarnLevel)
	s.settings.Logger = zap.New(core)

	clock := time.Unix(1_000_000, 0)
	timeNow = func() time.Time { return clock }
	t.Cleanup(func() { timeNow = time.Now })
	return s, logs, &clock
}

func resourceAttr(t *testing.T, md pmetric.Metrics, key string) (string, bool) {
	t.Helper()
	v, ok := md.ResourceMetrics().At(0).Resource().Attributes().Get(key)
	return v.Str(), ok
}

func TestIdentityOffByDefault(t *testing.T) {
	client := &fakeCIPClient{connected: true, identity: testIdentity}
	s := newTestScraper(t, client, []string{"TagA"})

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Zero(t, client.identityReads)
	_, ok := resourceAttr(t, md, "device.manufacturer")
	assert.False(t, ok)
}

func TestIdentityReadOncePerIntervalAndChangeLogged(t *testing.T) {
	client := &fakeCIPClient{connected: true, identity: testIdentity}
	s, logs, clock := newIdentityScraper(t, client)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	for key, want := range map[string]string{
		"device.manufacturer":                "Rockwell Automation/Allen-Bradley",
		"device.model.identifier":            "166",
		"device.model.name":                  "1769-L33ER",
		"industrial.device.firmware.version": "33.11",
		"industrial.device.serial_number":    "00C0FFEE",
	} {
		got, ok := resourceAttr(t, md, key)
		require.True(t, ok, key)
		assert.Equal(t, want, got, key)
	}

	// Within the interval the identity is not read again, but still reported.
	*clock = clock.Add(59 * time.Minute)
	md, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, client.identityReads)
	got, _ := resourceAttr(t, md, "industrial.device.firmware.version")
	assert.Equal(t, "33.11", got)
	assert.Zero(t, logs.Len(), "the first read sets the baseline")

	// A firmware update shows up on the next read, with a warning.
	*clock = clock.Add(time.Minute)
	client.identity.Revision = "34.1"
	md, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, client.identityReads)
	got, _ = resourceAttr(t, md, "industrial.device.firmware.version")
	assert.Equal(t, "34.1", got)
	require.Equal(t, 1, logs.FilterMessage("EtherNet/IP device identity changed").Len())
}

func TestIdentityFailureLoggedOnceAndTagsStillRead(t *testing.T) {
	client := &fakeCIPClient{
		connected:   true,
		readValues:  map[string]float64{"TagA": 7},
		identityErr: errors.New("attribute not supported"),
		identity:    testIdentity,
	}
	s, logs, clock := newIdentityScraper(t, client)

	for i := range 3 {
		md, err := s.scrape(context.Background())
		require.NoError(t, err, "an identity failure is not a scrape failure")
		assert.Equal(t, []float64{7}, gaugePoints(md, "ethernetip.tag.value"))
		_, ok := resourceAttr(t, md, "device.manufacturer")
		assert.False(t, ok)

		// A scrape inside the interval does not ask again.
		*clock = clock.Add(time.Minute)
		_, err = s.scrape(context.Background())
		require.NoError(t, err)
		assert.Equal(t, i+1, client.identityReads, "a failing device is asked once per interval, not per scrape")

		*clock = clock.Add(time.Hour)
	}
	assert.Equal(t, 1, logs.Len(), "logged once until a read succeeds")

	// A success clears the failure, so the next failure is logged again.
	client.identityErr = nil
	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	got, _ := resourceAttr(t, md, "device.manufacturer")
	assert.Equal(t, testIdentity.Manufacturer, got)
	client.identityErr = errors.New("timeout")
	*clock = clock.Add(time.Hour)
	_, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, logs.Len())
}

func TestIdentityReadAgainAfterReconnect(t *testing.T) {
	client := &fakeCIPClient{identity: testIdentity}
	s, logs, clock := newIdentityScraper(t, client)

	_, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, client.identityReads)

	// The device is swapped well inside the interval: the connection drops,
	// the session redials, and the new identity is read straight away.
	*clock = clock.Add(5 * time.Minute)
	client.connected = false
	client.identity.SerialNumber = "0BADCAFE"
	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, client.identityReads)
	got, _ := resourceAttr(t, md, "industrial.device.serial_number")
	assert.Equal(t, "0BADCAFE", got)
	assert.Equal(t, 1, logs.FilterMessage("EtherNet/IP device identity changed").Len())
}

func TestIdentityNotReadAfterScrapeDeadline(t *testing.T) {
	client := &fakeCIPClient{connected: true, identity: testIdentity}
	s, _, _ := newIdentityScraper(t, client)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = s.scrape(ctx)
	assert.Zero(t, client.identityReads)

	// Still due on the next scrape that has time for it.
	_, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, client.identityReads)
}

func TestIdentityNotReadWhenDeviceDown(t *testing.T) {
	client := &fakeCIPClient{connectErr: errors.New("refused"), identity: testIdentity}
	s, _, _ := newIdentityScraper(t, client)

	_, err := s.scrape(context.Background())
	require.Error(t, err)
	assert.Zero(t, client.identityReads)
}

func requirePartial(t *testing.T, err error, failed int) {
	t.Helper()
	require.Error(t, err)
	var pe scrapererror.PartialScrapeError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, failed, pe.Failed)
}

// gaugePoints returns the double values of the named gauge, or nil if the
// metric is absent.
func gaugePoints(md pmetric.Metrics, name string) []float64 {
	var out []float64
	rms := md.ResourceMetrics()
	for i := 0; i < rms.Len(); i++ {
		sms := rms.At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				if ms.At(k).Name() != name {
					continue
				}
				dps := ms.At(k).Gauge().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					dp := dps.At(l)
					if dp.ValueType() == pmetric.NumberDataPointValueTypeInt {
						out = append(out, float64(dp.IntValue()))
					} else {
						out = append(out, dp.DoubleValue())
					}
				}
			}
		}
	}
	return out
}
