//go:build linux

package sysfssensorsreceiver

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler/clocktest"
)

// bufferedIIO is an accelerometer with a buffer: accel_x (s16, index 0) and
// a timestamp (s64, index 1), so a scan is 16 bytes. Its own trigger is
// acc-dev0, and raw values are scaled by 0.5.
const bufferedIIO = `
l bus/iio/devices/iio:device0 ../../../devices/platform/acc/iio:device0
l bus/iio/devices/trigger0 ../../../devices/platform/acc/trigger0
f devices/platform/acc/trigger0/name acc-dev0
f devices/platform/acc/iio:device0/name acc
f devices/platform/acc/iio:device0/in_accel_x_raw 0
f devices/platform/acc/iio:device0/in_accel_scale 0.5
f devices/platform/acc/iio:device0/sampling_frequency 12.5
f devices/platform/acc/iio:device0/scan_elements/in_accel_x_en 0
f devices/platform/acc/iio:device0/scan_elements/in_accel_x_type le:s16/16>>0
f devices/platform/acc/iio:device0/scan_elements/in_accel_x_index 0
f devices/platform/acc/iio:device0/scan_elements/in_timestamp_en 0
f devices/platform/acc/iio:device0/scan_elements/in_timestamp_type le:s64/64>>0
f devices/platform/acc/iio:device0/scan_elements/in_timestamp_index 1
f devices/platform/acc/iio:device0/buffer/enable 0
f devices/platform/acc/iio:device0/buffer/length 2
f devices/platform/acc/iio:device0/trigger/current_trigger
`

const accDir = "devices/platform/acc/iio:device0"

// pipes opens a new pipe for every open of a device node and keeps the write
// ends, or fails with err when set.
type pipes struct {
	mu      sync.Mutex
	err     error
	writers []*os.File
	calls   atomic.Int64
}

func (p *pipes) open(string) (io.ReadCloser, error) {
	p.calls.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p.writers = append(p.writers, w)
	return r, nil
}

func (p *pipes) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

func (p *pipes) writer(t *testing.T, i int) *os.File {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.Greater(t, len(p.writers), i)
	return p.writers[i]
}

func (p *pipes) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.writers {
		_ = w.Close()
	}
}

type bufFixture struct {
	root, devPath string
	s             *sysfsScraper
	clk           *clocktest.Clock
	logs          *observer.ObservedLogs
	pipes         *pipes
}

// newBufFixture starts a scraper on manifest with a device node for
// iio:device0 and a rule that puts the device named name in buffered mode at
// 100 Hz.
func newBufFixture(t *testing.T, manifest, name string, adjust ...func(*Config)) *bufFixture {
	t.Helper()
	fx := &bufFixture{root: tree(t, nil, manifest), devPath: t.TempDir(), pipes: &pipes{}}
	writeNode(t, fx.devPath)
	cfg := testConfig(fx.root)
	cfg.DevPath = fx.devPath
	cfg.Hwmon.Enabled = false
	cfg.Devices = []DeviceRule{{Match: Filter{Device: name}, Mode: modeBuffered, SampleRate: 100}}
	for _, f := range adjust {
		f(cfg)
	}
	core, logs := observer.New(zapcore.DebugLevel)
	settings := receivertest.NewNopSettings(metadata.Type)
	settings.Logger = zap.New(core)
	fx.logs = logs
	fx.clk = clocktest.New(epoch)
	fx.s = newSysfsScraper(cfg, settings, fx.clk)
	fx.s.openDev = fx.pipes.open
	require.NoError(t, fx.s.start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, fx.s.shutdown(context.Background()))
		fx.pipes.closeAll()
	})
	return fx
}

func writeNode(t *testing.T, devPath string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(devPath, "iio"+":device0"), nil, 0o600))
}

// replug replaces the device node with a new file, as a replug does. The
// new file is made before the old one goes, so it can't reuse the inode, as
// devtmpfs gives a replugged device's node a new one.
func (fx *bufFixture) replug(t *testing.T) {
	t.Helper()
	tmp := filepath.Join(fx.devPath, "new-node")
	require.NoError(t, os.WriteFile(tmp, nil, 0o600))
	require.NoError(t, os.Rename(tmp, filepath.Join(fx.devPath, "iio"+":device0")))
}

func (fx *bufFixture) get(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fx.root, accDir, rel))
	require.NoError(t, err)
	return strings.TrimSpace(string(b))
}

func (fx *bufFixture) scrape(t *testing.T) pmetric.Metrics {
	t.Helper()
	md, err := fx.s.scrape(context.Background())
	require.NoError(t, err)
	return md
}

func (fx *bufFixture) fallbacks() int {
	return fx.logs.FilterMessage(bufferedFallbackMsg).Len()
}

// devices snapshots the device tree under devices/, which is what the
// receiver may write.
func (fx *bufFixture) devices(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(filepath.Join(fx.root, "devices"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	}))
	return out
}

// accScan encodes one scan of bufferedIIO.
func accScan(x int16, tsMillis int64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b, uint16(x))
	binary.LittleEndian.PutUint64(b[8:], uint64(tsMillis*1e6))
	return b
}

// droppedPoints returns the industrial.sensor.samples.dropped points by hw.id.
func droppedPoints(md pmetric.Metrics) map[string]pmetric.NumberDataPoint {
	out := map[string]pmetric.NumberDataPoint{}
	m, ok := byName(md)["industrial.sensor.samples.dropped"]
	if !ok {
		return out
	}
	dps := m.Sum().DataPoints()
	for i := 0; i < dps.Len(); i++ {
		id, _ := attr(dps.At(i), "hw.id")
		out[id] = dps.At(i)
	}
	return out
}

// dropped returns the samples.dropped value of a channel, or -1 when the
// scrape has none.
func dropped(md pmetric.Metrics, id string) float64 {
	dp, ok := droppedPoints(md)[id]
	if !ok {
		return -1
	}
	return value(dp)
}

func accelMax(t *testing.T, md pmetric.Metrics) (float64, bool) {
	t.Helper()
	m, ok := byName(md)["industrial.sensor.acceleration"]
	if !ok {
		return 0, false
	}
	dp, ok := pointsBy(t, m, attrStatistic)["max"]
	return value(dp), ok
}

func TestScrapeBufferedCapture(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	before := fx.devices(t)

	md := fx.scrape(t)
	assert.Zero(t, fx.clk.Tickers(), "a buffered device is not polled")
	assert.Equal(t, int64(1), fx.pipes.calls.Load())
	assert.Equal(t, "1", fx.get(t, "buffer/enable"))
	assert.Equal(t, "1", fx.get(t, "scan_elements/in_accel_x_en"))
	assert.Equal(t, "1", fx.get(t, "scan_elements/in_timestamp_en"))
	assert.Equal(t, "acc-dev0", fx.get(t, "trigger/current_trigger"))
	assert.Equal(t, "100", fx.get(t, "sampling_frequency"))
	dp, ok := droppedPoints(md)["platform/acc/accel_x"]
	require.True(t, ok, "samples.dropped for each buffered channel")
	assert.Len(t, droppedPoints(md), 1)
	ht, _ := attr(dp, attrType)
	assert.Equal(t, "acceleration", ht)
	axis, _ := attr(dp, attrAxis)
	assert.Equal(t, "x", axis)
	assertStatisticOnlyOnGauges(t, md)
	assert.Zero(t, value(dp))
	name, _ := attr(dp, "hw.name")
	assert.Equal(t, "acc", name)
	sub, _ := attr(dp, "industrial.sensor.subsystem")
	assert.Equal(t, "iio", sub)
	assert.Equal(t, pmetric.MetricTypeSum, byName(md)["industrial.sensor.samples.dropped"].Type())
	assert.True(t, byName(md)["industrial.sensor.samples.dropped"].Sum().IsMonotonic())

	// Timestamps 0, 10 and 40 ms at 100 Hz: the 30 ms gap lost two scans.
	var data []byte
	for i, ms := range []int64{0, 10, 40} {
		data = append(data, accScan(int16(2*(i+1)), ms)...)
	}
	fx.clk.Advance(100 * time.Millisecond) // the elapsed time bounds what can be lost
	_, err := fx.pipes.writer(t, 0).Write(data)
	require.NoError(t, err)

	seenMax := 0.0
	require.Eventually(t, func() bool {
		md := fx.scrape(t)
		if v, ok := accelMax(t, md); ok {
			seenMax = max(seenMax, v)
		}
		return seenMax == 3 && dropped(md, "platform/acc/accel_x") == 2
	}, waitFor, tickEvery)

	require.NoError(t, fx.s.shutdown(context.Background()))
	assert.Equal(t, before, fx.devices(t), "shutdown restores every file it changed")
}

// noBuffer is an IIO device without buffer support (no scan_elements).
const noBuffer = polledIIO

func TestScrapeBufferedFallsBackOnce(t *testing.T) {
	fx := newBufFixture(t, noBuffer, "therm")
	before := fx.devices(t)
	for range 3 {
		fx.scrape(t)
	}
	require.Equal(t, 1, fx.fallbacks(), "one WARN per device")
	entry := fx.logs.FilterMessage(bufferedFallbackMsg).All()[0]
	assert.Contains(t, entry.ContextMap()["error"], "scan_elements")
	assert.Equal(t, "platform/therm", entry.ContextMap()["device"])
	assert.Zero(t, fx.pipes.calls.Load(), "it fails before opening the node")
	assert.Equal(t, before, fx.devices(t), "nothing written")
	assert.Empty(t, droppedPoints(fx.scrape(t)))

	// The device is polled at the rule's rate instead.
	require.Equal(t, 1, fx.clk.Tickers())
	fx.clk.Advance(10 * time.Millisecond)
	require.Eventually(t, func() bool {
		v, ok := temperatureMean(t, fx.scrape(t))
		return ok && v == 1
	}, waitFor, tickEvery)
}

func TestScrapeBufferedReadErrorFallsBack(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	before := fx.devices(t)
	fx.scrape(t)
	require.Equal(t, "1", fx.get(t, "buffer/enable"))

	require.NoError(t, fx.pipes.writer(t, 0).Close()) // the reader sees EOF
	require.Eventually(t, func() bool {
		fx.scrape(t)
		return fx.fallbacks() == 1
	}, waitFor, tickEvery)
	assert.Equal(t, before, fx.devices(t), "the device is restored")
	assert.Equal(t, 1, fx.clk.Tickers(), "and polled")

	for range 2 {
		fx.scrape(t)
	}
	assert.Equal(t, 1, fx.fallbacks())
	assert.Equal(t, int64(1), fx.pipes.calls.Load(), "no retry until the device reappears")
}

func TestScrapeBufferedRetriesAfterReplug(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.pipes.setErr(fs.ErrPermission)
	fx.scrape(t)
	fx.scrape(t)
	require.Equal(t, 1, fx.fallbacks())
	require.Equal(t, int64(1), fx.pipes.calls.Load())
	require.Equal(t, 1, fx.clk.Tickers())

	fx.pipes.setErr(nil)
	fx.replug(t)
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load(), "a new node is retried")
	assert.Zero(t, fx.clk.Tickers(), "the poller stopped")
	assert.Equal(t, "1", fx.get(t, "buffer/enable"))
}

// A node that appears where there was none is a new device too.
func TestScrapeBufferedRetriesWhenTheNodeAppears(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	require.NoError(t, os.Remove(filepath.Join(fx.devPath, "iio"+":device0")))
	fx.pipes.setErr(fs.ErrNotExist)
	fx.scrape(t)
	require.Equal(t, 1, fx.fallbacks())

	fx.pipes.setErr(nil)
	writeNode(t, fx.devPath)
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load())
	assert.Equal(t, "1", fx.get(t, "buffer/enable"))
}

func TestScrapeBufferedRestartsOnANewNode(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	fx.replug(t)
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load())
	assert.Equal(t, "1", fx.get(t, "buffer/enable"))
	_, err := fx.pipes.writer(t, 0).Write(accScan(1, 0))
	assert.Error(t, err, "the old sampler closed its node")
	assert.Zero(t, fx.fallbacks())
}

func TestScrapeBufferedDeviceDisappears(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	before := fx.devices(t)
	fx.scrape(t)
	link := filepath.Join(fx.root, "bus", "iio", "devices", "iio"+":device0")
	target, err := os.Readlink(link)
	require.NoError(t, err)

	require.NoError(t, os.Remove(link))
	md := fx.scrape(t)
	assert.Equal(t, before, fx.devices(t), "a sampler that stops restores the device")
	assert.Empty(t, droppedPoints(md))
	assert.Zero(t, fx.clk.Tickers())

	require.NoError(t, os.Symlink(target, link))
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load(), "a device that comes back starts again")
}

func TestScrapeBufferedFailedDeviceRetriesWhenItComesBack(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.pipes.setErr(fs.ErrPermission)
	fx.scrape(t)
	link := filepath.Join(fx.root, "bus", "iio", "devices", "iio"+":device0")
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.NoError(t, os.Remove(link))
	fx.scrape(t)
	require.NoError(t, os.Symlink(target, link))
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load())
	assert.Equal(t, 2, fx.fallbacks(), "the returning device is tried, and warned about, again")
}

// Discovery reruns every scrape, and a running sampler gets the fresh
// conversions.
func TestScrapeBufferedPicksUpChangedScale(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	addToTree(t, fx.root, "f "+accDir+"/in_accel_scale 2\n")
	fx.scrape(t)
	require.Equal(t, int64(1), fx.pipes.calls.Load(), "same elements, same sampler")

	_, err := fx.pipes.writer(t, 0).Write(accScan(3, 0))
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		v, ok := accelMax(t, fx.scrape(t))
		return ok && v == 6
	}, waitFor, tickEvery)
}

func TestScrapeBufferedRestartsOnANewElement(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	addToTree(t, fx.root, `
f `+accDir+`/in_accel_y_raw 0
f `+accDir+`/scan_elements/in_accel_y_en 0
f `+accDir+`/scan_elements/in_accel_y_type le:s16/16>>0
f `+accDir+`/scan_elements/in_accel_y_index 2
`)
	fx.scrape(t)
	assert.Equal(t, int64(2), fx.pipes.calls.Load())
	assert.Equal(t, "1", fx.get(t, "scan_elements/in_accel_y_en"))
}

// The device's channels may match rules with different rates; the device
// runs at the highest.
func TestScrapeBufferedUsesTheHighestRate(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO+`
f `+accDir+`/in_temp_raw 0
f `+accDir+`/scan_elements/in_temp_en 0
f `+accDir+`/scan_elements/in_temp_type le:s16/16>>0
f `+accDir+`/scan_elements/in_temp_index 2
`, "acc", func(cfg *Config) {
		cfg.Devices = []DeviceRule{
			{Match: Filter{Type: "accel"}, Mode: modeBuffered, SampleRate: 50},
			{Match: Filter{Type: "temp"}, Mode: modeBuffered, SampleRate: 200},
		}
	})
	fx.scrape(t)
	assert.Equal(t, "200", fx.get(t, "sampling_frequency"))
	assert.Equal(t, "1", fx.get(t, "scan_elements/in_temp_en"))
}

// A processed channel (_input) has no raw value to convert, so the device is
// polled.
func TestScrapeBufferedProcessedChannelFallsBack(t *testing.T) {
	fx := newBufFixture(t, `
l bus/iio/devices/iio:device0 ../../../devices/platform/hum/iio:device0
f devices/platform/hum/iio:device0/name hum
f devices/platform/hum/iio:device0/in_humidityrelative_input 50000
`, "hum")
	fx.scrape(t)
	require.Equal(t, 1, fx.fallbacks())
	entry := fx.logs.FilterMessage(bufferedFallbackMsg).All()[0]
	assert.Contains(t, entry.ContextMap()["error"], "conversion")
	assert.Zero(t, fx.pipes.calls.Load())
	assert.Equal(t, 1, fx.clk.Tickers())
}

// At a rate of zero a buffered device is read once per scrape, like a polled
// one.
func TestScrapeBufferedAtRateZero(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc", func(cfg *Config) {
		cfg.IIO.SampleRate = 0
		cfg.Devices[0].SampleRate = 0
	})
	md := fx.scrape(t)
	assert.Zero(t, fx.pipes.calls.Load())
	assert.Equal(t, "0", fx.get(t, "buffer/enable"))
	_, ok := accelMax(t, md)
	assert.True(t, ok)
}

// A file that is gone (the device was unplugged) is expected when
// restoring, so it is logged at DEBUG; other failures at WARN.
func TestScrapeBufferedLogsRestoreFailures(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	require.NoError(t, os.Remove(filepath.Join(fx.root, accDir, "buffer", "length")))
	fx.replug(t)
	fx.scrape(t)
	logs := fx.logs.FilterMessage(restoreFailedMsg).All()
	require.Len(t, logs, 1)
	assert.Equal(t, zapcore.DebugLevel, logs[0].Level)
	assert.Contains(t, logs[0].ContextMap()["error"], "length")
}

func TestScrapeBufferedWarnsOnOtherRestoreFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	require.NoError(t, os.Chmod(filepath.Join(fx.root, accDir, "buffer", "length"), 0o444))
	fx.replug(t)
	fx.scrape(t)
	logs := fx.logs.FilterMessage(restoreFailedMsg).All()
	require.NotEmpty(t, logs)
	assert.Equal(t, zapcore.WarnLevel, logs[0].Level)
}

// While the buffer is on, the kernel refuses sysfs reads of the device's
// channels (iio_device_claim_direct fails, so drivers return EBUSY). So
// every stats channel of a buffered device that has a scan element joins the
// capture, whichever rule matched it.
func TestScrapeBufferedFoldsInChannelsOfOtherRules(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO+`
f `+accDir+`/in_temp_raw 0
f `+accDir+`/scan_elements/in_temp_en 0
f `+accDir+`/scan_elements/in_temp_type le:s16/16>>0
f `+accDir+`/scan_elements/in_temp_index 2
`, "acc", func(cfg *Config) {
		cfg.Devices = []DeviceRule{
			{Match: Filter{Type: "accel"}, Mode: modeBuffered, SampleRate: 100},
			{Match: Filter{Type: "temp"}, SampleRate: 10},
		}
	})
	fx.scrape(t)
	assert.Equal(t, "1", fx.get(t, "scan_elements/in_temp_en"))
	assert.Zero(t, fx.clk.Tickers(), "nothing of the device is polled")
	assert.Equal(t, "100", fx.get(t, "sampling_frequency"))
}

// unbuffered adds to bufferedIIO a step counter (cumulative, read once per
// scrape) and a humidity channel without a scan element. Their files are
// directories, so any sysfs read of them fails, as EBUSY would on a real
// device with its buffer on.
const unbuffered = bufferedIIO + `
d ` + accDir + `/in_steps_raw
d ` + accDir + `/in_humidityrelative_raw
`

// Channels of a buffered device that can't join the capture are not read
// while it runs: no errors, nothing emitted, one DEBUG per appearance.
func TestScrapeBufferedSkipsTheOtherChannels(t *testing.T) {
	fx := newBufFixture(t, unbuffered, "acc")
	for range 3 {
		md := fx.scrape(t)
		assert.NotContains(t, byName(md), "industrial.sensor.steps")
		assert.NotContains(t, byName(md), "industrial.sensor.humidity")
	}
	assert.Zero(t, fx.clk.Tickers(), "the humidity channel is not polled")
	// The rule asked for humidity in buffered mode, and it has no scan
	// element: that is worth an INFO. The step counter can't be buffered at
	// all, so it is a DEBUG.
	logs := fx.logs.FilterMessage(skippedChannelsMsg).All()
	require.Len(t, logs, 1)
	assert.Equal(t, zapcore.DebugLevel, logs[0].Level)
	assert.Equal(t, []any{"platform/acc/steps"}, logs[0].ContextMap()["channels"])
	rule := fx.logs.FilterMessage(skippedRuleMsg).All()
	require.Len(t, rule, 1)
	assert.Equal(t, zapcore.InfoLevel, rule[0].Level)
	assert.Equal(t, []any{"platform/acc/humidityrelative"}, rule[0].ContextMap()["channels"])

	fx.replug(t) // a new appearance logs again
	fx.scrape(t)
	assert.Len(t, fx.logs.FilterMessage(skippedChannelsMsg).All(), 2)
	assert.Len(t, fx.logs.FilterMessage(skippedRuleMsg).All(), 2)
}

// A skipped channel that no buffered rule matched is only a DEBUG.
func TestScrapeBufferedSkipsUnmatchedChannelsQuietly(t *testing.T) {
	fx := newBufFixture(t, unbuffered, "acc", func(cfg *Config) {
		cfg.Devices = []DeviceRule{{Match: Filter{Type: "accel"}, Mode: modeBuffered, SampleRate: 100}}
	})
	fx.scrape(t)
	assert.Empty(t, fx.logs.FilterMessage(skippedRuleMsg).All())
	logs := fx.logs.FilterMessage(skippedChannelsMsg).All()
	require.Len(t, logs, 1)
	assert.ElementsMatch(t, []any{"platform/acc/steps", "platform/acc/humidityrelative"}, logs[0].ContextMap()["channels"])
}

// A restore that fails for a gone file and for another reason is a WARN:
// DEBUG is only for failures that are all a gone device.
func TestScrapeBufferedWarnsOnMixedRestoreFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	require.NoError(t, os.Remove(filepath.Join(fx.root, accDir, "buffer", "length")))
	require.NoError(t, os.Chmod(filepath.Join(fx.root, accDir, "buffer", "enable"), 0o444))
	fx.replug(t)
	fx.scrape(t)
	logs := fx.logs.FilterMessage(restoreFailedMsg).All()
	require.NotEmpty(t, logs)
	assert.Equal(t, zapcore.WarnLevel, logs[0].Level)
}

// When the device falls back, its other channels are read as usual.
func TestScrapeBufferedFallbackReadsTheOtherChannels(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO+`
f `+accDir+`/in_steps_raw 42
`, "acc")
	fx.pipes.setErr(fs.ErrPermission)
	md := fx.scrape(t)
	require.Equal(t, 1, fx.fallbacks())
	assert.Equal(t, 42.0, value(points(get(t, byName(md), "industrial.sensor.steps")).At(0)))
	assert.Empty(t, fx.logs.FilterMessage(skippedChannelsMsg).All())
}

// samples.dropped is cumulative under one start time, so it never goes down
// when a sampler restarts.
func TestScrapeBufferedDroppedSurvivesARestart(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	fx.clk.Advance(100 * time.Millisecond)
	_, err := fx.pipes.writer(t, 0).Write(append(accScan(1, 0), accScan(1, 30)...)) // 2 lost
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return dropped(fx.scrape(t), "platform/acc/accel_x") == 2
	}, waitFor, tickEvery)

	fx.replug(t)
	md := fx.scrape(t)
	require.Equal(t, int64(2), fx.pipes.calls.Load())
	assert.Equal(t, 2.0, dropped(md, "platform/acc/accel_x"), "the restarted sampler adds to the count")

	fx.clk.Advance(100 * time.Millisecond)
	_, err = fx.pipes.writer(t, 1).Write(append(accScan(1, 0), accScan(1, 40)...)) // 3 lost
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return dropped(fx.scrape(t), "platform/acc/accel_x") == 5
	}, waitFor, tickEvery)
}

// Without a timestamp element overruns can't be found, so samples.dropped
// is not reported rather than reported as 0.
func TestScrapeBufferedWithoutTimestampReportsNoDrops(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	for _, s := range []string{"en", "type", "index"} {
		require.NoError(t, os.Remove(filepath.Join(fx.root, accDir, "scan_elements", "in_timestamp_"+s)))
	}
	md := fx.scrape(t)
	require.Equal(t, "1", fx.get(t, "buffer/enable"))
	assert.Empty(t, droppedPoints(md))
}

func TestShutdownRestoresAndReportsFailures(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	fx.scrape(t)
	require.NoError(t, os.Remove(filepath.Join(fx.root, accDir, "buffer", "length")))
	err := fx.s.shutdown(context.Background())
	require.ErrorContains(t, err, "length")
	assert.Equal(t, "0", fx.get(t, "buffer/enable"))

	// A scrape after shutdown starts nothing.
	fx.scrape(t)
	assert.Equal(t, int64(1), fx.pipes.calls.Load())
	assert.Zero(t, fx.clk.Tickers())
}

// allGone sees through single wraps as well as joins: a wrapped join that
// holds one gone file and one other failure is not all gone.
func TestAllGone(t *testing.T) {
	gone := &fs.PathError{Op: "open", Path: "/sys/x", Err: syscall.ENOENT}
	nodev := &fs.PathError{Op: "write", Path: "/sys/y", Err: syscall.ENODEV}
	denied := &fs.PathError{Op: "write", Path: "/sys/z", Err: syscall.EACCES}
	assert.True(t, allGone(gone))
	assert.True(t, allGone(errors.Join(gone, fmt.Errorf("restore: %w", nodev))))
	assert.True(t, allGone(fmt.Errorf("stop: %w", errors.Join(gone, nodev))))
	assert.False(t, allGone(denied))
	assert.False(t, allGone(errors.Join(gone, denied)))
	assert.False(t, allGone(fmt.Errorf("stop: %w", errors.Join(gone, denied))))
}

// A device that rejects the rate (EINVAL), as the stock iio_dummy and chips
// with a few discrete rates do, still captures, at its own rate: one WARN
// per capture start names the file, the rate and the error. Its own trigger
// paces the scans at its 12.5 Hz, so timestamps 0, 80 and 320 ms lost two.
func TestScrapeBufferedRejectedRateKeepsCapturing(t *testing.T) {
	fx := newBufFixture(t, bufferedIIO, "acc")
	freq, err := filepath.EvalSymlinks(filepath.Join(fx.root, accDir, "sampling_frequency"))
	require.NoError(t, err)
	var mu sync.Mutex
	var freqWrites []string
	fx.s.writeDev = func(path string, b []byte) error {
		if path == freq {
			mu.Lock()
			freqWrites = append(freqWrites, string(b))
			mu.Unlock()
			return &fs.PathError{Op: "write", Path: path, Err: syscall.EINVAL}
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			return err
		}
		_, werr := f.Write(b)
		return errors.Join(werr, f.Close())
	}
	before := fx.devices(t)

	for range 3 {
		fx.scrape(t)
	}
	assert.Zero(t, fx.fallbacks())
	assert.Zero(t, fx.clk.Tickers(), "a buffered device is not polled")
	assert.Equal(t, "1", fx.get(t, "buffer/enable"))
	assert.Equal(t, "12.5", fx.get(t, "sampling_frequency"))
	logs := fx.logs.FilterMessage(rateRejectedMsg).All()
	require.Len(t, logs, 1, "one WARN per capture start")
	assert.Equal(t, zapcore.WarnLevel, logs[0].Level)
	fields := logs[0].ContextMap()
	assert.Equal(t, "platform/acc", fields["device"])
	assert.Equal(t, freq, fields["file"])
	assert.Equal(t, 100.0, fields["rate"])
	assert.Contains(t, fields["error"], "invalid argument")

	var data []byte
	for _, ms := range []int64{0, 80, 320} {
		data = append(data, accScan(2, ms)...)
	}
	fx.clk.Advance(400 * time.Millisecond)
	_, err = fx.pipes.writer(t, 0).Write(data)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return dropped(fx.scrape(t), "platform/acc/accel_x") == 2
	}, waitFor, tickEvery)

	fx.replug(t) // a new capture start warns again
	fx.scrape(t)
	assert.Len(t, fx.logs.FilterMessage(rateRejectedMsg).All(), 2)

	require.NoError(t, fx.s.shutdown(context.Background()))
	assert.Equal(t, before, fx.devices(t), "shutdown restores every file it changed")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"100", "100"}, freqWrites, "never written back")
}
