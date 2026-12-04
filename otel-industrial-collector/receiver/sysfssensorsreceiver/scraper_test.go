//go:build linux

package sysfssensorsreceiver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/golden"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/pdatatest/pmetrictest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/scraper/scrapererror"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler/clocktest"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs/sysfstest"
)

const waitFor, tickEvery = 5 * time.Second, 5 * time.Millisecond

var epoch = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// tree builds a sysfs tree from manifests under testdata/sysfs and extra
// manifest text.
func tree(t *testing.T, files []string, extra string) string {
	t.Helper()
	var b strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("testdata", "sysfs", f))
		require.NoError(t, err)
		b.Write(data)
		b.WriteString("\n")
	}
	b.WriteString(extra)
	return sysfstest.Materialize(t, b.String())
}

// addToTree adds manifest entries to an existing tree.
func addToTree(t *testing.T, root, manifest string) {
	t.Helper()
	require.NoError(t, sysfstest.Build(root, strings.NewReader(manifest)))
}

func testConfig(root string) *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.RootPath = root
	return cfg
}

// startScraper starts a scraper on a fake clock and shuts it down at the end
// of the test.
func startScraper(t *testing.T, cfg *Config) (*sysfsScraper, *clocktest.Clock) {
	t.Helper()
	clk := clocktest.New(epoch)
	s := newSysfsScraper(cfg, receivertest.NewNopSettings(metadata.Type), clk)
	require.NoError(t, s.start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, s.shutdown(context.Background())) })
	return s, clk
}

func compareGolden(t *testing.T, name string, actual pmetric.Metrics) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	expected, err := golden.ReadMetrics(path)
	require.NoError(t, err)
	require.NoError(t, pmetrictest.CompareMetrics(expected, actual,
		pmetrictest.IgnoreTimestamp(),
		pmetrictest.IgnoreStartTimestamp(),
		pmetrictest.IgnoreMetricDataPointsOrder(),
	))
}

func TestScrapeHwmonGolden(t *testing.T) {
	cfg := testConfig(tree(t, []string{"hwmon-laptop.txt"}, ""))
	cfg.IIO.Enabled = false
	s, _ := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	compareGolden(t, "hwmon-laptop.yaml", md)
	assertStatisticOnlyOnGauges(t, md)
}

func TestScrapeIIOGolden(t *testing.T) {
	cfg := testConfig(tree(t, []string{"iio-dummy.txt", "iio-i2c.txt", "iio-misc.txt"}, ""))
	cfg.Hwmon.Enabled = false
	cfg.IIO.SampleRate = 0 // one read per scrape, so the output is deterministic
	cfg.Devices = []DeviceRule{{Match: Filter{Device: "hts221"}, Statistics: []string{"max", "rms"}}}
	s, clk := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Zero(t, clk.Tickers(), "no poller runs at sample_rate 0")
	compareGolden(t, "iio.yaml", md)
	assertStatisticOnlyOnGauges(t, md)
}

// noStatistic are the metrics that never carry industrial.sensor.statistic.
var noStatistic = map[string]bool{
	"hw.status": true, "hw.energy": true, "hw.voltage.nominal": true,
	"industrial.sensor.fan.target": true, "industrial.sensor.samples": true,
	"industrial.sensor.steps": true, "industrial.sensor.count": true,
	"industrial.sensor.samples.dropped": true,
}

func assertStatisticOnlyOnGauges(t *testing.T, md pmetric.Metrics) {
	t.Helper()
	for name, m := range byName(md) {
		want := !noStatistic[name] && !strings.HasSuffix(name, ".limit")
		dps := points(m)
		for i := 0; i < dps.Len(); i++ {
			_, has := attr(dps.At(i), attrStatistic)
			assert.Equal(t, want, has, name)
			ht, _ := attr(dps.At(i), attrType)
			assert.NotEmpty(t, ht, "hw.type on every point of %s", name)
		}
	}
}

func TestScrapeFilters(t *testing.T) {
	cfg := testConfig(tree(t, []string{"hwmon-laptop.txt", "iio-i2c.txt"}, ""))
	cfg.IIO.SampleRate = 0
	cfg.Include = []Filter{{Device: "coretemp"}, {Subsystem: "iio"}}
	cfg.Exclude = []Filter{{Device: "lps25h"}, {Device: "platform/coretemp.0/temp1"}}
	s, _ := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	names := map[string]bool{}
	for _, m := range byName(md) {
		dps := points(m)
		for i := 0; i < dps.Len(); i++ {
			n, _ := attr(dps.At(i), "hw.name")
			id, _ := attr(dps.At(i), "hw.id")
			assert.NotEqual(t, "platform/coretemp.0/temp1", id)
			names[n] = true
		}
	}
	assert.True(t, names["hts221"])
	assert.True(t, names["Core 0"])
	assert.False(t, names["lps25h"])
	assert.False(t, names["Package id 0"])
	assert.False(t, names["Composite"], "nvme is not included")
}

const oneHwmon = `
l class/hwmon/hwmon0 ../../devices/platform/chip/hwmon/hwmon0
l devices/platform/chip/hwmon/hwmon0/device ../../../chip
f devices/platform/chip/hwmon/hwmon0/name chip
f devices/platform/chip/hwmon/hwmon0/temp1_input 40000
`

const secondHwmon = `
l class/hwmon/hwmon1 ../../devices/platform/other/hwmon/hwmon1
l devices/platform/other/hwmon/hwmon1/device ../../../other
f devices/platform/other/hwmon/hwmon1/name other
f devices/platform/other/hwmon/hwmon1/in0_input 3300
`

func TestScrapeDeviceAppears(t *testing.T) {
	root := tree(t, nil, oneHwmon)
	s, _ := startScraper(t, testConfig(root))

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Contains(t, byName(md), "hw.temperature")
	require.NotContains(t, byName(md), "hw.voltage")

	addToTree(t, root, secondHwmon)
	md, err = s.scrape(context.Background())
	require.NoError(t, err)
	got := byName(md)
	require.Contains(t, got, "hw.temperature")
	require.Contains(t, got, "hw.voltage")
	assert.InDelta(t, 3.3, value(pointsBy(t, get(t, got, "hw.voltage"), attrStatistic)["mean"]), 1e-12)
}

// polledIIO is one IIO device whose temperature is (raw + offset) * scale
// millidegrees.
const polledIIO = `
l bus/iio/devices/iio:device0 ../../../devices/platform/therm/iio:device0
f devices/platform/therm/iio:device0/name therm
f devices/platform/therm/iio:device0/in_temp_raw 1000
f devices/platform/therm/iio:device0/in_temp_scale 1
`

func polledConfig(root string) *Config {
	cfg := testConfig(root)
	cfg.Hwmon.Enabled = false
	cfg.IIO.SampleRate = 10
	return cfg
}

// temperatureMean returns the mean of hw.temperature, if the scrape has one.
func temperatureMean(t *testing.T, md pmetric.Metrics) (float64, bool) {
	t.Helper()
	m, ok := byName(md)["hw.temperature"]
	if !ok {
		return 0, false
	}
	return value(pointsBy(t, m, attrStatistic)["mean"]), true
}

func TestScrapePolledDevice(t *testing.T) {
	root := tree(t, nil, polledIIO)
	s, clk := startScraper(t, polledConfig(root))

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, clk.Tickers(), "the scrape started a poller")
	_, ok := temperatureMean(t, md)
	assert.False(t, ok, "zero samples emit nothing for the channel")
	assert.NotContains(t, byName(md), "industrial.sensor.samples")

	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool {
		md, err := s.scrape(context.Background())
		require.NoError(t, err)
		v, ok := temperatureMean(t, md)
		return ok && v == 1
	}, waitFor, tickEvery)
}

func TestScrapeRuleSetsSampleRate(t *testing.T) {
	root := tree(t, nil, polledIIO)
	cfg := polledConfig(root)
	cfg.IIO.SampleRate = 0
	cfg.Devices = []DeviceRule{{Match: Filter{Device: "therm"}, SampleRate: 50, Statistics: []string{"peak_to_peak"}}}
	s, clk := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, clk.Tickers(), "the rule's rate starts a poller")
	assert.NotContains(t, byName(md), "hw.temperature")

	clk.Advance(20 * time.Millisecond)
	require.Eventually(t, func() bool {
		md, err := s.scrape(context.Background())
		require.NoError(t, err)
		m, ok := byName(md)["hw.temperature"]
		if !ok {
			return false
		}
		byStat := pointsBy(t, m, attrStatistic)
		_, p2p := byStat["peak_to_peak"]
		return len(byStat) == 1 && p2p
	}, waitFor, tickEvery)
}

// Discovery reruns on every scrape and the poller gets the fresh channels, so
// a scale the driver changed shows up at the next scrape.
func TestScrapePicksUpChangedScale(t *testing.T) {
	root := tree(t, nil, polledIIO)
	s, clk := startScraper(t, polledConfig(root))

	_, err := s.scrape(context.Background())
	require.NoError(t, err)

	addToTree(t, root, "f devices/platform/therm/iio:device0/in_temp_scale 2\n")
	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	_, ok := temperatureMean(t, md)
	require.False(t, ok, "no tick yet")

	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool {
		md, err := s.scrape(context.Background())
		require.NoError(t, err)
		v, ok := temperatureMean(t, md)
		return ok && v == 2
	}, waitFor, tickEvery)

	addToTree(t, root, "f devices/platform/therm/iio:device0/in_temp_raw 3000\n")
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool {
		md, err := s.scrape(context.Background())
		require.NoError(t, err)
		v, ok := temperatureMean(t, md)
		return ok && v == 6
	}, waitFor, tickEvery)
}

func TestScrapeDeviceDisappearsStopsPoller(t *testing.T) {
	root := tree(t, nil, polledIIO)
	s, clk := startScraper(t, polledConfig(root))

	_, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, clk.Tickers())

	require.NoError(t, os.Remove(filepath.Join(root, "bus", "iio", "devices", "iio:device0")))
	_, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Zero(t, clk.Tickers(), "the removed device's poller stopped")
}

func TestScrapePollerErrors(t *testing.T) {
	root := tree(t, nil, polledIIO)
	s, clk := startScraper(t, polledConfig(root))

	_, err := s.scrape(context.Background())
	require.NoError(t, err)

	// The poller still holds the channel, so its next read fails.
	require.NoError(t, os.Remove(filepath.Join(root, "devices", "platform", "therm", "iio:device0", "in_temp_raw")))
	clk.Advance(100 * time.Millisecond)

	// This scrape stops the poller (the channel is gone from the tree), which
	// waits for the failed read, so its error is in this scrape.
	md, err := s.scrape(context.Background())
	require.Error(t, err)
	assert.True(t, scrapererror.IsPartialScrapeError(err))
	assert.Contains(t, err.Error(), "platform/therm/temp")
	assert.Contains(t, err.Error(), "in_temp_raw")
	assert.Zero(t, md.MetricCount())

	_, err = s.scrape(context.Background())
	require.NoError(t, err, "errors are reported once")
}

const brokenHwmon = `
l class/hwmon/hwmon0 ../../devices/platform/chip/hwmon/hwmon0
l devices/platform/chip/hwmon/hwmon0/device ../../../chip
f devices/platform/chip/hwmon/hwmon0/name chip
f devices/platform/chip/hwmon/hwmon0/temp1_input 40000
f devices/platform/chip/hwmon/hwmon0/temp1_max bogus
f devices/platform/chip/hwmon/hwmon0/temp1_crit 90000
f devices/platform/chip/hwmon/hwmon0/temp1_alarm bogus
f devices/platform/chip/hwmon/hwmon0/temp1_crit_alarm 1
f devices/platform/chip/hwmon/hwmon0/temp2_input bogus
f devices/platform/chip/hwmon/hwmon0/temp2_fault 1
f devices/platform/chip/hwmon/hwmon0/in1_input 1000
f devices/platform/chip/hwmon/hwmon0/in1_label VCore
f devices/platform/chip/hwmon/hwmon0/in1_max_alarm 1
f devices/platform/chip/hwmon/hwmon0/intrusion0_alarm 1
f devices/platform/chip/hwmon/hwmon0/intrusion1_alarm bogus
f devices/platform/chip/hwmon/hwmon0/energy1_input bogus
f devices/platform/chip/hwmon/hwmon0/energy1_fault 1
f devices/platform/chip/hwmon/hwmon0/temp3_input bogus
f devices/platform/chip/hwmon/hwmon0/temp3_fault bogus
`

// statusOf returns the active hw.state of each hw.id.
func statusOf(t *testing.T, md pmetric.Metrics) map[string]string {
	t.Helper()
	out := map[string]string{}
	dps := points(get(t, byName(md), "hw.status"))
	for i := 0; i < dps.Len(); i++ {
		id, _ := attr(dps.At(i), "hw.id")
		state, _ := attr(dps.At(i), "hw.state")
		if _, seen := out[id]; !seen {
			out[id] = ""
		}
		if dps.At(i).IntValue() == 1 {
			out[id] = state
		}
	}
	return out
}

func TestScrapeReadErrorsArePartial(t *testing.T) {
	root := tree(t, nil, brokenHwmon+
		// An IIO device whose scale can't be read is left out by discovery.
		"f bus/iio/devices/iio:device0/name bad\n"+
		"f bus/iio/devices/iio:device0/in_temp_raw 1\n"+
		"f bus/iio/devices/iio:device0/in_temp_scale bogus\n"+
		// IIO discovery doesn't read values, so this one fails at scrape time.
		"f bus/iio/devices/iio:device1/name pedometer\n"+
		"f bus/iio/devices/iio:device1/in_steps_input bogus\n")
	cfg := testConfig(root)
	cfg.IIO.SampleRate = 0
	s, _ := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.Error(t, err)
	var pse scrapererror.PartialScrapeError
	require.ErrorAs(t, err, &pse)
	assert.Equal(t, 7, pse.Failed, "temp1_max, temp1_alarm, temp3_fault, temp3_input, intrusion1_alarm, steps, discovery: %v", err)
	for _, s := range []string{"temp1_max", "temp1_alarm", "temp3_fault", "temp3_input", "intrusion1_alarm", "in_steps_input", "in_temp_scale"} {
		assert.Contains(t, err.Error(), s)
	}
	for _, s := range []string{"temp2_input", "energy1_input"} {
		assert.NotContains(t, err.Error(), s, "a faulted channel's value is not read")
	}

	got := byName(md)
	temps := points(get(t, got, "hw.temperature"))
	require.Equal(t, 3, temps.Len(), "temp1 min, max, mean; temp2 is faulted, temp3 can't be read")
	assert.Equal(t, 40.0, value(temps.At(0)))
	limits := pointsBy(t, get(t, got, "hw.temperature.limit"), "hw.limit_type")
	assert.Len(t, limits, 1, "temp1_crit only")
	assert.Equal(t, 90.0, value(limits["high.critical"]))
	assert.NotContains(t, got, "hw.energy", "energy1 is faulted")
	assert.NotContains(t, got, "industrial.sensor.steps")

	assert.Equal(t, map[string]string{
		"platform/chip/temp1":      "failed", // crit_alarm; the unreadable alarm is skipped
		"platform/chip/temp2":      "failed", // fault
		"platform/chip/energy1":    "failed", // fault
		"platform/chip/in1":        "degraded",
		"platform/chip/intrusion0": "degraded",
	}, statusOf(t, md), "intrusion1 and temp3 have no readable flag, so no status")
}

func TestScrapeAlarmsClear(t *testing.T) {
	root := tree(t, nil, oneHwmon+"f devices/platform/chip/hwmon/hwmon0/temp1_alarm 1\n")
	s, _ := startScraper(t, testConfig(root))

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"platform/chip/temp1": "degraded"}, statusOf(t, md))

	addToTree(t, root, "f devices/platform/chip/hwmon/hwmon0/temp1_alarm 0\n")
	md, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"platform/chip/temp1": "ok"}, statusOf(t, md))
}

func TestScrapeFanUnitIsRPM(t *testing.T) {
	cfg := testConfig(tree(t, []string{"hwmon-laptop.txt"}, ""))
	cfg.IIO.Enabled = false
	s, _ := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	got := byName(md)
	for _, n := range []string{"hw.fan.speed", "hw.fan.speed.limit", "industrial.sensor.fan.target"} {
		require.Contains(t, got, n)
		assert.Equal(t, "rpm", got[n].Unit(), n)
	}
}

func TestShutdownStopsPollers(t *testing.T) {
	root := tree(t, nil, polledIIO)
	clk := clocktest.New(epoch)
	s := newSysfsScraper(polledConfig(root), receivertest.NewNopSettings(metadata.Type), clk)
	require.NoError(t, s.start(context.Background(), componenttest.NewNopHost()))

	_, err := s.scrape(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, clk.Tickers())

	require.NoError(t, s.shutdown(context.Background()))
	assert.Zero(t, clk.Tickers())

	// A scrape after shutdown starts nothing.
	_, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Zero(t, clk.Tickers())
	require.NoError(t, s.shutdown(context.Background()), "shutdown twice is fine")
}

func TestShutdownWithoutStart(t *testing.T) {
	s := newSysfsScraper(testConfig(t.TempDir()), receivertest.NewNopSettings(metadata.Type), clocktest.New(epoch))
	require.NoError(t, s.shutdown(context.Background()))
}

func TestReceiverEndToEnd(t *testing.T) {
	cfg := testConfig(tree(t, nil, oneHwmon))
	cfg.CollectionInterval = 10 * time.Millisecond
	sink := new(consumertest.MetricsSink)
	r, err := newMetricsReceiver(cfg, receivertest.NewNopSettings(metadata.Type), sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return sink.DataPointCount() > 0 }, waitFor, tickEvery)
	require.NoError(t, r.Shutdown(context.Background()))
}

const quaternionIIO = `
l bus/iio/devices/iio:device0 ../../../devices/platform/orient/iio:device0
f devices/platform/orient/iio:device0/name orient
f devices/platform/orient/iio:device0/in_rot_quaternion_raw 1 2 3 4
`

func TestScrapeQuaternionAtRateZero(t *testing.T) {
	root := tree(t, nil, quaternionIIO)
	cfg := polledConfig(root)
	cfg.IIO.SampleRate = 0
	s, _ := startScraper(t, cfg)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	got := map[string]float64{}
	dps := points(get(t, byName(md), "industrial.sensor.rotation.quaternion"))
	for i := 0; i < dps.Len(); i++ {
		if st, _ := attr(dps.At(i), attrStatistic); st == "mean" {
			axis, _ := attr(dps.At(i), attrAxis)
			got[axis] = value(dps.At(i))
		}
	}
	assert.Equal(t, map[string]float64{"x": 1, "y": 2, "z": 3, "w": 4}, got)

	// A file with the wrong number of values fails every component.
	addToTree(t, root, "f devices/platform/orient/iio:device0/in_rot_quaternion_raw 1 2\n")
	md, err = s.scrape(context.Background())
	var pse scrapererror.PartialScrapeError
	require.ErrorAs(t, err, &pse)
	assert.Equal(t, 4, pse.Failed)
	assert.Contains(t, err.Error(), "want 4 values, got 2")
	assert.Zero(t, md.MetricCount())
}

const faultedHwmon = `
l class/hwmon/hwmon0 ../../devices/platform/chip/hwmon/hwmon0
l devices/platform/chip/hwmon/hwmon0/device ../../../chip
f devices/platform/chip/hwmon/hwmon0/name chip
f devices/platform/chip/hwmon/hwmon0/temp1_input bogus
f devices/platform/chip/hwmon/hwmon0/temp1_fault 1
`

// A permanently faulted sensor is reported by hw.status failed, not by a
// scrape error on every interval.
func TestScrapeFaultedChannelIsNotAnError(t *testing.T) {
	root := tree(t, nil, faultedHwmon)
	s, _ := startScraper(t, testConfig(root))

	for range 2 {
		md, err := s.scrape(context.Background())
		require.NoError(t, err)
		assert.NotContains(t, byName(md), "hw.temperature")
		assert.Equal(t, map[string]string{"platform/chip/temp1": "failed"}, statusOf(t, md))
	}

	// Once the fault clears, the value is read again.
	addToTree(t, root, "f devices/platform/chip/hwmon/hwmon0/temp1_fault 0\nf devices/platform/chip/hwmon/hwmon0/temp1_input 25000\n")
	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"platform/chip/temp1": "ok"}, statusOf(t, md))
	assert.Equal(t, 25.0, value(pointsBy(t, get(t, byName(md), "hw.temperature"), attrStatistic)["mean"]))
}

// The siblings of a multi-value file get their values from one read: after
// the first component is read, the file can vanish and the others still come
// from that read.
func TestFileCacheReadsAFileOnce(t *testing.T) {
	root := tree(t, nil, quaternionIIO)
	chs, err := sysfs.Discover(root, false, true)
	require.NoError(t, err)
	require.Len(t, chs, 4)
	byAxis := map[string]sysfs.Channel{}
	for _, c := range chs {
		byAxis[c.Axis] = c
	}

	fc := fileCache{}
	v, err := fc.read(byAxis["x"])
	require.NoError(t, err)
	assert.Equal(t, 1.0, v)

	require.NoError(t, os.Remove(byAxis["x"].ValueFile))
	v, err = fc.read(byAxis["y"])
	require.NoError(t, err, "y comes from the cached read")
	assert.Equal(t, 2.0, v)

	// A fresh cache reads the file again, which is gone now.
	_, err = fileCache{}.read(byAxis["y"])
	require.Error(t, err)
}
