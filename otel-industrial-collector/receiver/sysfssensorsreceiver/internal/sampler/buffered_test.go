//go:build linux

package sampler_test

import (
	"context"
	"encoding/binary"
	"errors"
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

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler/clocktest"
)

// node is the device's directory and dev node name. Kernel names contain ':',
// which no committed path may, so the fake tree is built at test time.
const node = "iio" + ":device0"

// hrtimerName is the trigger the sampler creates for node.
const hrtimerName = "sysfssensors-iio-device0"

// fakeDev is a fake IIO device "acc" with accel_x and accel_y (s16, indexes
// 0 and 1), a timestamp (s64, index 2), and temp (index 3) left enabled by
// someone else. Its own trigger is acc-dev0, and configfs has the hrtimer
// directory. A scan is 16 bytes: x at 0, y at 2, the timestamp at 8.
type fakeDev struct {
	root, devPath, configfs, dir string
	clk                          *clocktest.Clock
}

func newFakeDev(t *testing.T) *fakeDev {
	t.Helper()
	root := t.TempDir()
	f := &fakeDev{
		root:     root,
		devPath:  t.TempDir(),
		configfs: filepath.Join(root, "kernel", "config"),
		dir:      filepath.Join(root, "bus", "iio", "devices", node),
		clk:      clocktest.New(epoch),
	}
	for rel, content := range map[string]string{
		"name":                             "acc",
		"sampling_frequency":               "100",
		"scan_elements/in_accel_x_en":      "0",
		"scan_elements/in_accel_x_type":    "le:s16/16>>0",
		"scan_elements/in_accel_x_index":   "0",
		"scan_elements/in_accel_y_en":      "0",
		"scan_elements/in_accel_y_type":    "le:s16/16>>0",
		"scan_elements/in_accel_y_index":   "1",
		"scan_elements/in_timestamp_en":    "0",
		"scan_elements/in_timestamp_type":  "le:s64/64>>0",
		"scan_elements/in_timestamp_index": "2",
		"scan_elements/in_temp_en":         "1",
		"scan_elements/in_temp_type":       "le:s16/16>>0",
		"scan_elements/in_temp_index":      "3",
		"buffer/enable":                    "0",
		"buffer/length":                    "2",
		"trigger/current_trigger":          "",
	} {
		writeFile(t, filepath.Join(f.dir, rel), content+"\n")
	}
	f.trigger(t, "trigger0", "acc-dev0")
	require.NoError(t, os.MkdirAll(filepath.Join(f.configfs, "iio", "triggers", "hrtimer"), 0o755))
	writeFile(t, filepath.Join(f.devPath, node), "")
	return f
}

// trigger adds a trigger directory to the bus, as the kernel lists it.
func (f *fakeDev) trigger(t *testing.T, dir, name string) string {
	t.Helper()
	d := filepath.Join(f.root, "bus", "iio", "devices", dir)
	writeFile(t, filepath.Join(d, "name"), name+"\n")
	return d
}

func (f *fakeDev) get(t *testing.T, rel string) string {
	t.Helper()
	return strings.TrimSpace(readFile(t, filepath.Join(f.dir, rel)))
}

func (f *fakeDev) set(t *testing.T, rel, content string) {
	t.Helper()
	writeFile(t, filepath.Join(f.dir, rel), content+"\n")
}

func (f *fakeDev) config(open func(string) (io.ReadCloser, error)) sampler.BufferedConfig {
	return sampler.BufferedConfig{Root: f.root, DevPath: f.devPath, ConfigFS: f.configfs, Open: open, Clock: f.clk}
}

func (f *fakeDev) spec(rate float64, chans ...sampler.BufferedChannel) sampler.BufferedSpec {
	return sampler.BufferedSpec{DeviceDir: f.dir, Rate: rate, Chans: chans}
}

// snapshot maps every file and directory under root to its contents.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[p] = "<dir>"
			return nil
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	}))
	return out
}

func scaled(key, scan string, scale float64) sampler.BufferedChannel {
	return sampler.BufferedChannel{Key: key, Scan: scan, Convert: func(raw float64) float64 { return raw * scale }}
}

func accel(scale float64) []sampler.BufferedChannel {
	return []sampler.BufferedChannel{scaled("x", "accel_x", scale), scaled("y", "accel_y", scale)}
}

// scan encodes one 16-byte scan of fakeDev.
func scan(x, y int16, ts int64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[0:], uint16(x))
	binary.LittleEndian.PutUint16(b[2:], uint16(y))
	binary.LittleEndian.PutUint64(b[8:], uint64(ts))
	return b
}

// feed is a device node that hands out queued chunks one Read at a time,
// blocks when there are none, and fails reads once closed, like a real
// node whose file is closed.
type feed struct {
	chunks  chan []byte
	closed  chan struct{}
	once    sync.Once
	end     error // returned once chunks is closed
	pending []byte
	entered atomic.Int64 // Read calls
	sent    int64        // chunks delivered, by the test goroutine
}

func newFeed() *feed { return &feed{chunks: make(chan []byte), closed: make(chan struct{})} }

func (f *feed) Read(p []byte) (int, error) {
	f.entered.Add(1)
	if len(f.pending) == 0 {
		select {
		case c, ok := <-f.chunks:
			if !ok {
				return 0, f.end
			}
			f.pending = c
		case <-f.closed:
			return 0, os.ErrClosed
		}
	}
	n := copy(p, f.pending)
	f.pending = f.pending[n:]
	return n, nil
}

// deliver hands one chunk to the reader and waits until it has dealt with
// it and is waiting in its next Read, so a test can move the fake clock
// between reads without racing the reader's clock reading. Each chunk must
// fit one read.
func (f *feed) deliver(t *testing.T, chunk []byte) {
	t.Helper()
	f.chunks <- chunk
	f.sent++
	require.Eventually(t, func() bool { return f.entered.Load() > f.sent }, wait, tick)
}

func (f *feed) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

// opener returns rc for any path, counting calls and recording the path.
type opener struct {
	rc    io.ReadCloser
	err   error
	calls atomic.Int64
	mu    sync.Mutex
	path  string
}

func (o *opener) open(p string) (io.ReadCloser, error) {
	o.calls.Add(1)
	o.mu.Lock()
	o.path = p
	o.mu.Unlock()
	if o.err != nil {
		return nil, o.err
	}
	return o.rc, nil
}

func newBuffered(t *testing.T, f *fakeDev, rc io.ReadCloser, rate float64, chans ...sampler.BufferedChannel) (*sampler.Buffered, *aggregate.Aggregator) {
	t.Helper()
	agg := aggregate.New()
	o := &opener{rc: rc}
	b, err := sampler.NewBuffered(f.spec(rate, chans...), f.config(o.open), agg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Stop() })
	return b, agg
}

func TestBufferedPreparesAndRestoresTheDevice(t *testing.T) {
	f := newFakeDev(t)
	before := snapshot(t, f.root)
	o := &opener{rc: newFeed()}
	b, err := sampler.NewBuffered(f.spec(50, accel(1)...), f.config(o.open), aggregate.New())
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(f.devPath, node), o.path)
	assert.Equal(t, "1", f.get(t, "scan_elements/in_accel_x_en"))
	assert.Equal(t, "1", f.get(t, "scan_elements/in_accel_y_en"))
	assert.Equal(t, "1", f.get(t, "scan_elements/in_timestamp_en"))
	assert.Equal(t, "0", f.get(t, "scan_elements/in_temp_en"), "an element left on would change the layout")
	assert.Equal(t, "50", f.get(t, "sampling_frequency"))
	assert.Equal(t, "acc-dev0", f.get(t, "trigger/current_trigger"), "the device's own trigger")
	assert.Equal(t, "64", f.get(t, "buffer/length"))
	assert.Equal(t, "1", f.get(t, "buffer/enable"))
	assert.True(t, b.CountsOverruns())

	b.Start(context.Background())
	require.NoError(t, b.Stop())
	assert.Equal(t, before, snapshot(t, f.root), "every recorded file is restored")
	require.NoError(t, b.Stop(), "Stop is idempotent")
}

func TestBufferedLengthCoversOneSecond(t *testing.T) {
	f := newFakeDev(t)
	newBuffered(t, f, newFeed(), 1000.5, accel(1)...)
	assert.Equal(t, "1001", f.get(t, "buffer/length"))
}

func TestBufferedKeepsAUsableCurrentTrigger(t *testing.T) {
	f := newFakeDev(t)
	f.trigger(t, "trigger1", "shared-hrtimer")
	f.set(t, "trigger/current_trigger", "shared-hrtimer")
	b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, "shared-hrtimer", f.get(t, "trigger/current_trigger"))
	require.NoError(t, b.Stop())
	assert.Equal(t, "shared-hrtimer", f.get(t, "trigger/current_trigger"))
}

func TestBufferedReplacesAnUnusableCurrentTrigger(t *testing.T) {
	f := newFakeDev(t)
	f.set(t, "trigger/current_trigger", "gone")
	b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, "acc-dev0", f.get(t, "trigger/current_trigger"))
	require.NoError(t, b.Stop())
	assert.Equal(t, "gone", f.get(t, "trigger/current_trigger"))
}

// Two devices with the same name each have a trigger; the one numbered like
// the device wins over another that only shares the name prefix.
func TestBufferedPrefersTheTriggerNumberedLikeTheDevice(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	f.trigger(t, "trigger3", "acc-dev1")
	f.trigger(t, "trigger4", "acc-dev0")
	f.trigger(t, "trigger5", "accel-dev0")
	newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, "acc-dev0", f.get(t, "trigger/current_trigger"))
}

func TestBufferedUsesATriggerPrefixedByTheDeviceName(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	f.trigger(t, "trigger3", "accel-dev0")
	f.trigger(t, "trigger4", "acc-trigger")
	f.trigger(t, "trigger6", "unnamed-trigger")
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger7"), 0o755))
	newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, "acc-trigger", f.get(t, "trigger/current_trigger"))
}

// With no usable trigger, the sampler creates an iio-trig-hrtimer through
// configfs, sets its rate, and removes it on Stop. The kernel lists the new
// trigger on the bus; the fake does so up front.
func TestBufferedCreatesAndRemovesAnHrtimerTrigger(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	before := snapshot(t, f.root)

	b, _ := newBuffered(t, f, newFeed(), 25, accel(1)...)
	created := filepath.Join(f.configfs, "iio", "triggers", "hrtimer", hrtimerName)
	assert.DirExists(t, created)
	assert.Equal(t, "25", strings.TrimSpace(readFile(t, filepath.Join(td, "sampling_frequency"))))
	assert.Equal(t, hrtimerName, f.get(t, "trigger/current_trigger"))

	require.NoError(t, b.Stop())
	assert.NoDirExists(t, created)
	// The trigger's own rate is not recorded or restored: the trigger goes
	// away with its configfs directory (the fake keeps its bus entry).
	assert.Equal(t, "25", strings.TrimSpace(readFile(t, filepath.Join(td, "sampling_frequency"))))
	after := snapshot(t, f.root)
	delete(after, filepath.Join(td, "sampling_frequency"))
	delete(before, filepath.Join(td, "sampling_frequency"))
	assert.Equal(t, before, after)
}

// A trigger directory left by a crash is reused, and removed on Stop.
func TestBufferedReusesALeftoverHrtimerTrigger(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	created := filepath.Join(f.configfs, "iio", "triggers", "hrtimer", hrtimerName)
	require.NoError(t, os.Mkdir(created, 0o755))

	b, _ := newBuffered(t, f, newFeed(), 25, accel(1)...)
	assert.Equal(t, hrtimerName, f.get(t, "trigger/current_trigger"))
	require.NoError(t, b.Stop())
	assert.NoDirExists(t, created)
}

func TestBufferedReportsAFailedTriggerRemoval(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	b, _ := newBuffered(t, f, newFeed(), 25, accel(1)...)
	created := filepath.Join(f.configfs, "iio", "triggers", "hrtimer", hrtimerName)
	writeFile(t, filepath.Join(created, "busy"), "")
	err := b.Stop()
	require.Error(t, err)
	assert.Contains(t, err.Error(), hrtimerName)
	assert.Equal(t, "0", f.get(t, "buffer/enable"), "the device is restored even so")
}

// A device without a trigger directory fills its buffer itself (a hardware
// FIFO), and one without sampling_frequency has a fixed rate.
func TestBufferedWithoutTriggerOrFrequency(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "trigger")))
	require.NoError(t, os.Remove(filepath.Join(f.dir, "sampling_frequency")))
	before := snapshot(t, f.root)
	b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, "1", f.get(t, "buffer/enable"))
	require.NoError(t, b.Stop())
	assert.Equal(t, before, snapshot(t, f.root))
}

// The device's directory is usually a link on the bus. The sampler works
// through the resolved directory, so it can still restore the device after
// the bus entry is gone.
func TestBufferedResolvesTheDeviceLink(t *testing.T) {
	f := newFakeDev(t)
	real := filepath.Join(f.root, "devices", "platform", "acc", node)
	require.NoError(t, os.MkdirAll(filepath.Dir(real), 0o755))
	require.NoError(t, os.Rename(f.dir, real))
	require.NoError(t, os.Symlink(real, f.dir))
	b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
	require.NoError(t, os.Remove(f.dir))
	require.NoError(t, b.Stop())
	assert.Equal(t, "0", strings.TrimSpace(readFile(t, filepath.Join(real, "buffer", "enable"))))
}

func TestBufferedDecodesIntoTheAggregator(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, agg := newBuffered(t, f, fd, 100, accel(0.5)...)
	b.Start(context.Background())

	// One scan in pieces, then two in one chunk: whole scans are decoded
	// whatever the read boundaries.
	s1 := scan(2, -4, 0)
	fd.chunks <- s1[:5]
	fd.chunks <- s1[5:]
	fd.chunks <- append(scan(4, -8, 10e6), scan(6, -12, 20e6)...)

	got := map[string]aggregate.Stats{}
	require.Eventually(t, func() bool {
		for k, s := range agg.Snapshot() {
			g := got[k]
			if g.Count == 0 {
				g.Min, g.Max = s.Min, s.Max
			}
			g.Count += s.Count
			g.Min, g.Max = min(g.Min, s.Min), max(g.Max, s.Max)
			got[k] = g
		}
		return got["x"].Count == 3 && got["y"].Count == 3
	}, wait, tick)
	assert.Equal(t, 1.0, got["x"].Min)
	assert.Equal(t, 3.0, got["x"].Max)
	assert.Equal(t, -6.0, got["y"].Min)
	assert.Equal(t, -2.0, got["y"].Max)
	assert.Zero(t, b.Dropped())
	require.NoError(t, b.Err())
}

// A repeated element (a quaternion) decodes to element#i, which maps to the
// channels in the order x y z w.
func TestBufferedQuaternion(t *testing.T) {
	f := newFakeDev(t)
	for rel, content := range map[string]string{
		"scan_elements/in_rot_quaternion_en":    "0",
		"scan_elements/in_rot_quaternion_type":  "le:s32/32X4>>0",
		"scan_elements/in_rot_quaternion_index": "4",
	} {
		f.set(t, rel, content)
	}
	var chans []sampler.BufferedChannel
	for i, axis := range []string{"x", "y", "z", "w"} {
		chans = append(chans, scaled(axis, "rot_quaternion#"+string(rune('0'+i)), 1))
	}
	fd := newFeed()
	b, agg := newBuffered(t, f, fd, 100, chans...)
	b.Start(context.Background())

	// The quaternion slot is 16 bytes at 0 and the timestamp 8 at 16; the
	// scan is aligned to the largest slot, 32 bytes.
	s := make([]byte, 32)
	for i, v := range []int32{1, -2, 3, -4} {
		binary.LittleEndian.PutUint32(s[4*i:], uint32(v))
	}
	fd.chunks <- s
	got := map[string]float64{}
	require.Eventually(t, func() bool {
		for k, st := range agg.Snapshot() {
			got[k] = st.Mean
		}
		return len(got) == 4
	}, wait, tick)
	assert.Equal(t, map[string]float64{"x": 1, "y": -2, "z": 3, "w": -4}, got)
}

// A gap of more than 1.5 periods between scan timestamps counts the missing
// scans: round(gap/period) - 1.
func TestBufferedCountsOverruns(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...) // period 10 ms
	b.Start(context.Background())

	f.clk.Advance(200 * time.Millisecond)      // room for 20 scans, so the gaps count in full
	fd.chunks <- scans(0, 10, 24, 54, 55, 115) // gaps 10, 14, 30 (2), 1, 60 (5)
	require.Eventually(t, func() bool { return b.Dropped() == 7 }, wait, tick)
}

// scans encodes scans of fakeDev at the timestamps, in milliseconds.
func scans(ms ...int64) []byte {
	var b []byte
	for _, m := range ms {
		b = append(b, scan(0, 0, m*1e6)...)
	}
	return b
}

// scansNS encodes scans of fakeDev at the timestamps, in nanoseconds.
func scansNS(ns ...int64) []byte {
	var b []byte
	for _, n := range ns {
		b = append(b, scan(0, 0, n)...)
	}
	return b
}

// A device on its own data-ready trigger may run a few percent fast (MEMS
// output data rate tolerance). Over time it delivers more scans than the
// configured rate allows, and that must not stop real losses being counted.
// 100 Hz configured, a scan every 9.9 ms, 20 reads of 50 scans with the
// clock moving to match, then a gap of 5 periods: 4 lost.
func TestBufferedCountsLossesOnAFastDevice(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	const tick = int64(9_900_000) // ns
	k := int64(0)
	for range 20 {
		f.clk.Advance(50 * time.Duration(tick))
		var ts []int64
		for range 50 {
			ts = append(ts, k*tick)
			k++
		}
		fd.deliver(t, scansNS(ts...))
	}
	require.Zero(t, b.Dropped())
	f.clk.Advance(5 * time.Duration(tick))
	fd.deliver(t, scansNS((k+4)*tick)) // scans k to k+3 lost
	require.Eventually(t, func() bool { return b.Dropped() == 4 }, wait, 5*time.Millisecond)
}

// A forward wall clock step smaller than the slack (the buffer's span plus
// three periods) can't be told from lost scans, so it counts as up to about
// slack/period drops, once per step. Here 300 ms at 100 Hz: 30.
func TestBufferedSmallForwardStepCountsAsLoss(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	f.clk.Advance(20 * time.Millisecond)
	fd.deliver(t, scans(0, 10))
	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(320)) // 20 ms on the device, plus a 300 ms step
	require.Eventually(t, func() bool { return b.Dropped() == 30 }, wait, tick)
	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(330))
	assert.Never(t, func() bool { return b.Dropped() != 30 }, 50*time.Millisecond, tick)
}

// msRange is the timestamps from to to, step apart, in milliseconds.
func msRange(from, to, step int64) []int64 {
	var out []int64
	for m := from; m <= to; m += step {
		out = append(out, m)
	}
	return out
}

// After a stall the kernel buffer fills and drops the newest scans. The
// first read returns old scans with no gap, and the gap shows in a later
// read with little time since the one before, so the bound and the clock
// step check measure from a reference, not the last read. At 100 Hz with
// buffer/length 100 and a 1.5 s stall: scans 0 to 990 ms are kept, 1000 to
// 1490 ms are lost (50), and 1500 ms arrives after.
func TestBufferedCountsLossesAfterAStall(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	f.clk.Advance(1500 * time.Millisecond)
	fd.deliver(t, scans(msRange(0, 630, 10)...)) // a whole read: 64 scans
	f.clk.Advance(time.Millisecond)
	fd.deliver(t, scans(append(msRange(640, 990, 10), 1500)...))
	require.Eventually(t, func() bool { return b.Dropped() == 50 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 50 }, 50*time.Millisecond, tick)
}

// A stall far longer than the buffer holds is still lost scans, not a clock
// step: the monotonic clock moved as far as the timestamps did.
func TestBufferedLongStallIsNotAClockStep(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	f.clk.Advance(5 * time.Second)
	fd.deliver(t, scans(msRange(0, 630, 10)...))
	f.clk.Advance(time.Millisecond)
	fd.deliver(t, scans(append(msRange(640, 990, 10), 5000)...)) // 1000 to 4990 ms lost: 400
	require.Eventually(t, func() bool { return b.Dropped() == 400 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 400 }, 50*time.Millisecond, tick)
}

// IIO timestamps follow CLOCK_REALTIME by default, so an NTP step (a
// gateway without an RTC jumps from 1970 to now) moves them by years. A
// gap far beyond the elapsed time is a clock step: nothing is counted and
// gaps are measured from the new time.
func TestBufferedForwardClockStep(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	stepped := int64(1_700_000_000_000) // ms: 2023, from 1970
	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(0))
	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(stepped))
	f.clk.Advance(40 * time.Millisecond)
	fd.deliver(t, scans(stepped+40)) // 3 lost after the step
	require.Eventually(t, func() bool { return b.Dropped() == 3 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 3 }, 50*time.Millisecond, tick)
}

func TestBufferedBackwardClockStep(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(1_700_000_000_000))
	f.clk.Advance(10 * time.Millisecond)
	fd.deliver(t, scans(0)) // stepped back to 1970
	f.clk.Advance(30 * time.Millisecond)
	fd.deliver(t, scans(30)) // 2 lost after the step
	require.Eventually(t, func() bool { return b.Dropped() == 2 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 2 }, 50*time.Millisecond, tick)
}

// A kept trigger runs at its own rate, so its sampling_frequency sets the
// expected period.
func TestBufferedUsesAKeptTriggerRate(t *testing.T) {
	f := newFakeDev(t)
	td := f.trigger(t, "trigger1", "shared-hrtimer")
	writeFile(t, filepath.Join(td, "sampling_frequency"), "50\n")
	f.set(t, "trigger/current_trigger", "shared-hrtimer")
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	f.clk.Advance(200 * time.Millisecond)
	fd.chunks <- scans(0, 20, 40, 60, 100) // 20 ms apart at 50 Hz, then one lost
	require.Eventually(t, func() bool { return b.Dropped() == 1 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 1 }, 50*time.Millisecond, tick)
}

// Without a timestamp element there is nothing to find gaps in.
func TestBufferedWithoutTimestamp(t *testing.T) {
	f := newFakeDev(t)
	for _, s := range []string{"en", "type", "index"} {
		require.NoError(t, os.Remove(filepath.Join(f.dir, "scan_elements", "in_timestamp_"+s)))
	}
	fd := newFeed()
	b, agg := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())
	fd.chunks <- []byte{1, 0, 2, 0, 3, 0, 4, 0} // x y, then x y: 4-byte scans
	n := int64(0)
	require.Eventually(t, func() bool {
		n += agg.Snapshot()["x"].Count
		return n == 2
	}, wait, tick)
	assert.Zero(t, b.Dropped())
	assert.False(t, b.CountsOverruns())
}

// Channels outside the enabled set are ignored, and a scan key can feed
// several channels.
func TestBufferedFansOutAScanKey(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, agg := newBuffered(t, f, fd, 100, scaled("a", "accel_x", 1), scaled("b", "accel_x", 10))
	b.Start(context.Background())
	assert.Equal(t, "0", f.get(t, "scan_elements/in_accel_y_en"))
	fd.chunks <- []byte{3, 0, 0, 0, 0, 0, 0, 0} // x, then the timestamp at 8 (slot 8): 16 bytes
	fd.chunks <- make([]byte, 8)
	got := map[string]float64{}
	require.Eventually(t, func() bool {
		for k, st := range agg.Snapshot() {
			got[k] = st.Mean
		}
		return len(got) == 2
	}, wait, tick)
	assert.Equal(t, map[string]float64{"a": 3, "b": 30}, got)
}

func TestBufferedReadErrorAfterStart(t *testing.T) {
	f := newFakeDev(t)
	before := snapshot(t, f.root)
	fd := newFeed()
	fd.end = errors.New("device unplugged")
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())
	close(fd.chunks)
	require.Eventually(t, func() bool { return b.Err() != nil }, wait, tick)
	assert.ErrorContains(t, b.Err(), "device unplugged")
	assert.Contains(t, b.Err().Error(), node)
	require.NoError(t, b.Stop())
	assert.Equal(t, before, snapshot(t, f.root))
}

// The default opener reads the node with os.OpenFile, and the default
// clock is the real one. A regular file holds
// two scans and then ends, which a real node never does, so the end is a
// read error.
func TestBufferedDefaultOpener(t *testing.T) {
	f := newFakeDev(t)
	writeFile(t, filepath.Join(f.devPath, node), string(append(scan(2, 2, 0), scan(4, 4, 10e6)...)))
	agg := aggregate.New()
	cfg := f.config(nil)
	cfg.Clock = nil // and the real clock
	b, err := sampler.NewBuffered(f.spec(100, accel(1)...), cfg, agg)
	require.NoError(t, err)
	b.Start(context.Background())
	require.Eventually(t, func() bool { return b.Err() != nil }, wait, tick)
	assert.ErrorIs(t, b.Err(), io.EOF)
	assert.Equal(t, int64(2), agg.Snapshot()["x"].Count)
	require.NoError(t, b.Stop())
}

func TestBufferedDefaultOpenerFailure(t *testing.T) {
	f := newFakeDev(t)
	before := snapshot(t, f.root)
	require.NoError(t, os.Remove(filepath.Join(f.devPath, node)))
	_, err := sampler.NewBuffered(f.spec(100, accel(1)...), f.config(nil), aggregate.New())
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Equal(t, before, snapshot(t, f.root))
}

// A device without a name can't have a trigger of its own, so the sampler
// creates one even when another device's trigger is listed.
func TestBufferedUnnamedDeviceGetsAnHrtimer(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.Remove(filepath.Join(f.dir, "name")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	// What "<name>-dev<N>" and "<name>-" become for an empty name: not this
	// device's trigger.
	f.trigger(t, "trigger3", "-dev0")
	newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Equal(t, hrtimerName, f.get(t, "trigger/current_trigger"))
}

// leftover sets fakeDev up as a crashed collector left it: the buffer on,
// running on the collector's own hrtimer, with its elements enabled.
func leftover(t *testing.T, f *fakeDev, trigger string, withDir bool) {
	t.Helper()
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	if withDir {
		require.NoError(t, os.Mkdir(filepath.Join(f.configfs, "iio", "triggers", "hrtimer", hrtimerName), 0o755))
	}
	f.set(t, "trigger/current_trigger", trigger)
	f.set(t, "scan_elements/in_accel_x_en", "1")
	f.set(t, "scan_elements/in_timestamp_en", "1")
	f.set(t, "buffer/enable", "1")
}

// A buffer left on by a crashed collector, on its own hrtimer, is reset
// and captured, not treated as in use. The originals from before the crash
// are lost, so Stop leaves the reset state: buffer off, no trigger, no
// elements enabled.
func TestBufferedResetsACrashLeftover(t *testing.T) {
	for _, tt := range []struct {
		name    string
		trigger string
		withDir bool
	}{
		{"current trigger is ours", hrtimerName, false},
		{"our hrtimer directory exists", "acc-dev0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeDev(t)
			leftover(t, f, tt.trigger, tt.withDir)
			b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
			assert.Equal(t, "1", f.get(t, "buffer/enable"))
			assert.Equal(t, hrtimerName, f.get(t, "trigger/current_trigger"))
			assert.Equal(t, "0", f.get(t, "scan_elements/in_temp_en"))
			require.NoError(t, b.Stop())
			assert.Equal(t, "0", f.get(t, "buffer/enable"))
			assert.Equal(t, "", f.get(t, "trigger/current_trigger"))
			for _, e := range []string{"accel_x", "accel_y", "timestamp", "temp"} {
				assert.Equal(t, "0", f.get(t, "scan_elements/in_"+e+"_en"), e)
			}
			assert.NoDirExists(t, filepath.Join(f.configfs, "iio", "triggers", "hrtimer", hrtimerName))
		})
	}
}

// Nothing marks a buffer on another trigger as the collector's, so it is in
// use, and nothing is written.
func TestBufferedOtherLeftoverIsInUse(t *testing.T) {
	f := newFakeDev(t)
	leftover(t, f, "acc-dev0", false)
	before := snapshot(t, f.root)
	_, err := sampler.NewBuffered(f.spec(50, accel(1)...), f.config((&opener{rc: newFeed()}).open), aggregate.New())
	require.ErrorContains(t, err, "in use")
	assert.Equal(t, before, snapshot(t, f.root))
}

// A leftover reset is not attempted when the node can't be opened.
func TestBufferedLeftoverNotResetWithoutTheNode(t *testing.T) {
	f := newFakeDev(t)
	leftover(t, f, hrtimerName, true)
	before := snapshot(t, f.root)
	_, err := sampler.NewBuffered(f.spec(50, accel(1)...), f.config((&opener{err: fs.ErrPermission}).open), aggregate.New())
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.Equal(t, before, snapshot(t, f.root))
}

// A leftover that can't be reset is reported, and the node is closed.
func TestBufferedLeftoverResetFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	f := newFakeDev(t)
	leftover(t, f, hrtimerName, false)
	require.NoError(t, os.Chmod(filepath.Join(f.dir, "buffer", "enable"), 0o444))
	fd := newFeed()
	_, err := sampler.NewBuffered(f.spec(50, accel(1)...), f.config((&opener{rc: fd}).open), aggregate.New())
	require.ErrorContains(t, err, "leftover")
	_, rerr := fd.Read(make([]byte, 1))
	assert.ErrorIs(t, rerr, os.ErrClosed)
}

// Stop unblocks a read that is waiting for data, on a real file through
// Go's poller.
func TestBufferedStopUnblocksARead(t *testing.T) {
	f := newFakeDev(t)
	pr, pw, err := os.Pipe()
	require.NoError(t, err)
	defer func() { _ = pw.Close() }()
	b, agg := newBuffered(t, f, pr, 100, accel(1)...)
	b.Start(context.Background())
	b.Start(context.Background()) // a second Start is ignored

	_, err = pw.Write(scan(5, 5, 0))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return agg.Snapshot()["x"].Count == 1 }, wait, tick)

	stopped := make(chan error)
	go func() { stopped <- b.Stop() }()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(wait):
		require.FailNow(t, "Stop did not unblock the read")
	}
	require.NoError(t, b.Err(), "a read ended by Stop is not an error")
	assert.Equal(t, "0", f.get(t, "buffer/enable"))
}

func TestBufferedStopBeforeStart(t *testing.T) {
	f := newFakeDev(t)
	before := snapshot(t, f.root)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	require.NoError(t, b.Stop())
	assert.Equal(t, before, snapshot(t, f.root))
	_, err := fd.Read(make([]byte, 1))
	assert.ErrorIs(t, err, os.ErrClosed, "Stop closes the node")

	b.Start(context.Background()) // Start after Stop does nothing
	require.NoError(t, b.Stop())
	require.NoError(t, b.Err())
}

// Cancelling the context ends the read loop without an error; Stop still
// restores the device.
func TestBufferedContextCancel(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	ctx, cancel := context.WithCancel(context.Background())
	b.Start(ctx)
	cancel()
	require.Eventually(t, func() bool {
		_, err := fd.Read(make([]byte, 1))
		return errors.Is(err, os.ErrClosed)
	}, wait, tick)
	require.NoError(t, b.Err())
	require.NoError(t, b.Stop())
	assert.Equal(t, "0", f.get(t, "buffer/enable"))
}

func TestBufferedStopReportsRestoreErrors(t *testing.T) {
	f := newFakeDev(t)
	b, _ := newBuffered(t, f, newFeed(), 100, accel(1)...)
	require.NoError(t, os.Remove(filepath.Join(f.dir, "buffer", "length")))
	err := b.Stop()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "length")
	assert.Equal(t, "0", f.get(t, "buffer/enable"), "the other files are restored")
}

// SetChannels swaps in new conversions while the scan elements stay the
// same, and refuses a set that needs different elements.
func TestBufferedSetChannels(t *testing.T) {
	f := newFakeDev(t)
	fd := newFeed()
	b, agg := newBuffered(t, f, fd, 100, accel(1)...)
	b.Start(context.Background())

	require.True(t, b.SetChannels(accel(10)))
	fd.chunks <- scan(1, 2, 0)
	got := map[string]float64{}
	require.Eventually(t, func() bool {
		for k, st := range agg.Snapshot() {
			got[k] = st.Mean
		}
		return len(got) == 2
	}, wait, tick)
	assert.Equal(t, map[string]float64{"x": 10, "y": 20}, got)

	assert.False(t, b.SetChannels(accel(1)[:1]), "fewer elements")
	assert.False(t, b.SetChannels(nil), "no channels")
	assert.False(t, b.SetChannels([]sampler.BufferedChannel{scaled("x", "accel_x#0", 1), scaled("y", "accel_y", 1)}), "a repeat index on a plain element")
}

func TestBufferedSetupFailures(t *testing.T) {
	plain := accel(1)
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fakeDev)
		spec  func(f *fakeDev) sampler.BufferedSpec
		want  string
	}{
		{name: "no scan elements", want: "scan_elements",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "scan_elements")))
			}},
		{name: "no buffer", want: "enable",
			setup: func(t *testing.T, f *fakeDev) { require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "buffer"))) }},
		{name: "buffer in use", want: "in use",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "buffer/enable", "1") }},
		{name: "missing element", want: "magn_x",
			spec: func(f *fakeDev) sampler.BufferedSpec { return f.spec(100, scaled("m", "magn_x", 1)) }},
		{name: "bad type", want: "scan type",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_x_type", "xx:s16/16") }},
		{name: "missing type", want: "in_accel_x_type",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.Remove(filepath.Join(f.dir, "scan_elements", "in_accel_x_type")))
			}},
		{name: "bad index", want: "in_accel_x_index",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_x_index", "first") }},
		{name: "missing index", want: "in_accel_x_index",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.Remove(filepath.Join(f.dir, "scan_elements", "in_accel_x_index")))
			}},
		{name: "duplicate index", want: "duplicate scan index",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_y_index", "0") }},
		{name: "unreadable enable flag", want: "in_temp_en",
			setup: func(t *testing.T, f *fakeDev) {
				p := filepath.Join(f.dir, "scan_elements", "in_temp_en")
				require.NoError(t, os.Remove(p))
				require.NoError(t, os.Mkdir(p, 0o755))
			}},
		{name: "repeat index on a plain element", want: "accel_x#1",
			spec: func(f *fakeDev) sampler.BufferedSpec { return f.spec(100, scaled("x", "accel_x#1", 1)) }},
		{name: "plain key on a repeated element", want: "accel_x",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_x_type", "le:s16/16X4>>0") },
			spec:  func(f *fakeDev) sampler.BufferedSpec { return f.spec(100, scaled("x", "accel_x", 1)) }},
		{name: "repeat index out of range", want: "accel_x#4",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_x_type", "le:s16/16X4>>0") },
			spec:  func(f *fakeDev) sampler.BufferedSpec { return f.spec(100, scaled("x", "accel_x#4", 1)) }},
		{name: "non-canonical repeat index", want: "accel_x#01",
			setup: func(t *testing.T, f *fakeDev) { f.set(t, "scan_elements/in_accel_x_type", "le:s16/16X4>>0") },
			spec:  func(f *fakeDev) sampler.BufferedSpec { return f.spec(100, scaled("x", "accel_x#01", 1)) }},
		{name: "no channels", want: "no channels",
			spec: func(f *fakeDev) sampler.BufferedSpec { return f.spec(100) }},
		{name: "no conversion", want: "accel_x",
			spec: func(f *fakeDev) sampler.BufferedSpec {
				return f.spec(100, sampler.BufferedChannel{Key: "x", Scan: "accel_x"})
			}},
		{name: "no rate", want: "sample rate",
			spec: func(f *fakeDev) sampler.BufferedSpec { return f.spec(0, plain...) }},
		{name: "missing device", want: "no such file",
			spec: func(f *fakeDev) sampler.BufferedSpec {
				return sampler.BufferedSpec{DeviceDir: filepath.Join(f.root, "nope", node), Rate: 100, Chans: plain}
			}},
		{name: "unreadable current trigger", want: "current_trigger",
			setup: func(t *testing.T, f *fakeDev) {
				p := filepath.Join(f.dir, "trigger", "current_trigger")
				require.NoError(t, os.Remove(p))
				require.NoError(t, os.Mkdir(p, 0o755))
			}},
		{name: "no hrtimer support", want: "hrtimer",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
				require.NoError(t, os.RemoveAll(f.configfs))
			}},
		{name: "hrtimer never appears", want: "did not appear",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
			}},
		{name: "hrtimer without frequency", want: "sampling_frequency",
			setup: func(t *testing.T, f *fakeDev) {
				require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
				f.trigger(t, "trigger2", hrtimerName)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeDev(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			spec := f.spec(100, plain...)
			if tt.spec != nil {
				spec = tt.spec(f)
			}
			before := snapshot(t, f.root)
			fd := newFeed()
			o := &opener{rc: fd}
			b, err := sampler.NewBuffered(spec, f.config(o.open), aggregate.New())
			require.ErrorContains(t, err, tt.want)
			assert.Nil(t, b)
			assert.Equal(t, before, snapshot(t, f.root), "the device is as it was")
			if o.calls.Load() > 0 {
				_, rerr := fd.Read(make([]byte, 1))
				assert.ErrorIs(t, rerr, os.ErrClosed, "the node is closed")
			}
		})
	}
}

// A bus that can't be listed is reported (the sampler can't tell whether a
// trigger is usable).
func TestBufferedUnlistableBus(t *testing.T) {
	f := newFakeDev(t)
	cfg := f.config((&opener{rc: newFeed()}).open)
	cfg.Root = filepath.Join(f.root, "elsewhere")
	_, err := sampler.NewBuffered(f.spec(100, accel(1)...), cfg, aggregate.New())
	require.ErrorContains(t, err, "elsewhere")
	assert.Equal(t, "0", f.get(t, "buffer/enable"))
	assert.Equal(t, "1", f.get(t, "scan_elements/in_temp_en"), "restored")
}

// The node is opened before anything is written, so a node the collector may
// not open (EACCES) leaves the device untouched.
func TestBufferedOpenFailureWritesNothing(t *testing.T) {
	f := newFakeDev(t)
	before := snapshot(t, f.root)
	o := &opener{err: fs.ErrPermission}
	_, err := sampler.NewBuffered(f.spec(100, accel(1)...), f.config(o.open), aggregate.New())
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.Contains(t, err.Error(), node)
	assert.Equal(t, before, snapshot(t, f.root))
}

// A write that fails midway restores everything written before it.
func TestBufferedWriteFailureMidwayRestores(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	for _, rel := range []string{"buffer/length", "buffer/enable", "sampling_frequency", "trigger/current_trigger", "scan_elements/in_accel_y_en"} {
		t.Run(rel, func(t *testing.T) {
			f := newFakeDev(t)
			before := snapshot(t, f.root)
			require.NoError(t, os.Chmod(filepath.Join(f.dir, rel), 0o444))
			fd := newFeed()
			o := &opener{rc: fd}
			_, err := sampler.NewBuffered(f.spec(100, accel(1)...), f.config(o.open), aggregate.New())
			require.ErrorContains(t, err, filepath.Base(rel))
			assert.Equal(t, before, snapshot(t, f.root))
		})
	}
}

// The rate is written to the first frequency file the device has:
// sampling_frequency, else in_sampling_frequency (shared by all channels),
// else in_<type>_sampling_frequency for each captured type. Stop restores
// it, and files further down the order are left alone.
func TestBufferedFindsTheFrequencyFile(t *testing.T) {
	for _, tc := range []struct {
		name      string
		files     map[string]string // added to fakeDev; "" removes
		chans     []sampler.BufferedChannel
		set, kept map[string]string // after NewBuffered
	}{
		{
			name:  "sampling_frequency first",
			files: map[string]string{"in_sampling_frequency": "10"},
			set:   map[string]string{"sampling_frequency": "50"},
			kept:  map[string]string{"in_sampling_frequency": "10"},
		},
		{
			name: "shared by all",
			files: map[string]string{
				"sampling_frequency": "", "in_sampling_frequency": "10", "in_accel_sampling_frequency": "7",
			},
			set:  map[string]string{"in_sampling_frequency": "50"},
			kept: map[string]string{"in_accel_sampling_frequency": "7"},
		},
		{
			name: "shared by type",
			files: map[string]string{
				"sampling_frequency": "", "in_accel_sampling_frequency": "7", "in_temp_sampling_frequency": "3",
			},
			set:  map[string]string{"in_accel_sampling_frequency": "50"},
			kept: map[string]string{"in_temp_sampling_frequency": "3"},
		},
		{
			name: "shared by each captured type",
			files: map[string]string{
				"sampling_frequency": "", "in_accel_sampling_frequency": "7", "in_temp_sampling_frequency": "3",
			},
			chans: append(accel(1), scaled("t", "temp", 1)),
			set:   map[string]string{"in_accel_sampling_frequency": "50", "in_temp_sampling_frequency": "50"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeDev(t)
			for rel, content := range tc.files {
				if content == "" {
					require.NoError(t, os.Remove(filepath.Join(f.dir, rel)))
					continue
				}
				f.set(t, rel, content)
			}
			if tc.chans == nil {
				tc.chans = accel(1)
			}
			before := snapshot(t, f.root)
			b, _ := newBuffered(t, f, newFeed(), 50, tc.chans...)
			for rel, want := range tc.set {
				assert.Equal(t, want, f.get(t, rel), rel)
			}
			for rel, want := range tc.kept {
				assert.Equal(t, want, f.get(t, rel), rel)
			}
			require.NoError(t, b.Stop())
			assert.Equal(t, before, snapshot(t, f.root))
		})
	}
}

// fifoAttr replaces the device attribute rel with a FIFO that acts like a
// driver that rounds the rate: the first read returns orig, the next read
// (after the sampler's write) returns readback. Each write the FIFO takes
// is sent on writes. readBack fails the test unless the sampler read the
// readback value; when it didn't, it reads it, so the FIFO takes the
// restore write and Stop doesn't block.
func fifoAttr(t *testing.T, f *fakeDev, rel, orig, readback string) (writes <-chan string, readBack func()) {
	t.Helper()
	path := filepath.Join(f.dir, rel)
	require.NoError(t, os.Remove(path))
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	ch, served := make(chan string, 2), make(chan struct{})
	serve := func(s string) {
		w, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err == nil {
			_, _ = w.WriteString(s)
			_ = w.Close()
		}
	}
	drain := func() {
		r, err := os.Open(path)
		if err == nil {
			b, _ := io.ReadAll(r)
			_ = r.Close()
			ch <- string(b)
		}
	}
	go func() {
		serve(orig)
		drain()
		serve(readback)
		close(served)
		drain()
	}()
	return ch, func() {
		t.Helper()
		select {
		case <-served:
		case <-time.After(wait):
			r, err := os.Open(path)
			require.NoError(t, err)
			_, _ = io.ReadAll(r)
			_ = r.Close()
			t.Fatal("the sampler did not read the rate back")
		}
	}
}

// A driver may round the rate it is given, and the device paces its own
// scans (its own trigger here), so the rate read back after the write sets
// the expected period: at 104 Hz, 250 ms is 26 periods and 25 lost scans
// (at the 100 Hz asked for it would be 24).
func TestBufferedUsesTheRateReadBack(t *testing.T) {
	f := newFakeDev(t)
	writes, readBack := fifoAttr(t, f, "sampling_frequency", "100\n", "104.0\n")
	fd := newFeed()
	b, _ := newBuffered(t, f, fd, 100, accel(1)...)
	assert.Equal(t, "100", <-writes)
	readBack()
	assert.Equal(t, "acc-dev0", f.get(t, "trigger/current_trigger"))
	assert.True(t, b.CountsOverruns())
	b.Start(context.Background())

	f.clk.Advance(300 * time.Millisecond)
	fd.chunks <- scans(0, 250)
	require.Eventually(t, func() bool { return b.Dropped() == 25 }, wait, tick)
	assert.Never(t, func() bool { return b.Dropped() != 25 }, 50*time.Millisecond, tick)
	require.NoError(t, b.Stop())
	assert.Equal(t, "100\n", <-writes, "restored as it was read")
}

// A device that paces its own scans (its own trigger, or a FIFO with no
// trigger) and has no frequency to read runs at a rate the sampler can't
// know, so it counts no overruns, as without a timestamp.
func TestBufferedCountsNoOverrunsAtAnUnknownRate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove []string
	}{
		{name: "own trigger", remove: []string{"sampling_frequency"}},
		{name: "no trigger", remove: []string{"sampling_frequency", "trigger"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeDev(t)
			for _, rel := range tc.remove {
				require.NoError(t, os.RemoveAll(filepath.Join(f.dir, rel)))
			}
			fd := newFeed()
			b, agg := newBuffered(t, f, fd, 100, accel(1)...)
			assert.False(t, b.CountsOverruns())
			b.Start(context.Background())

			f.clk.Advance(100 * time.Millisecond)
			fd.chunks <- scans(0, 10, 50) // 3 lost at the 100 Hz asked for
			n := int64(0)
			require.Eventually(t, func() bool {
				n += agg.Snapshot()["x"].Count
				return n == 3
			}, wait, tick)
			assert.Zero(t, b.Dropped())
		})
	}
}

// rejecter writes sysfs files for the sampler (BufferedConfig.Write), but
// fails a write to a file in reject with its errno, as a driver refuses a
// value it doesn't take, and leaves the file as it was. It records every
// write it is asked for.
type rejecter struct {
	reject map[string]error // errno by resolved path
	mu     sync.Mutex
	writes map[string][]string // values by path
}

// newRejecter rejects writes to the files rel of the device directory dir
// with errno.
func newRejecter(t *testing.T, dir string, errno error, rel ...string) *rejecter {
	t.Helper()
	r := &rejecter{reject: map[string]error{}, writes: map[string][]string{}}
	for _, name := range rel {
		path, err := filepath.EvalSymlinks(filepath.Join(dir, name))
		require.NoError(t, err)
		r.reject[path] = errno
	}
	return r
}

func (r *rejecter) write(path string, b []byte) error {
	r.mu.Lock()
	r.writes[path] = append(r.writes[path], string(b))
	r.mu.Unlock()
	if errno, ok := r.reject[path]; ok {
		return &fs.PathError{Op: "write", Path: path, Err: errno}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	return errors.Join(werr, f.Close())
}

// wrote returns the values written to the device file rel of dir.
func (r *rejecter) wrote(t *testing.T, dir, rel string) []string {
	t.Helper()
	path, err := filepath.EvalSymlinks(filepath.Join(dir, rel))
	require.NoError(t, err)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.writes[path]
}

func newBufferedWith(t *testing.T, f *fakeDev, r *rejecter, rc io.ReadCloser, rate float64, chans ...sampler.BufferedChannel) *sampler.Buffered {
	t.Helper()
	o := &opener{rc: rc}
	cfg := f.config(o.open)
	cfg.Write = r.write
	b, err := sampler.NewBuffered(f.spec(rate, chans...), cfg, aggregate.New())
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Stop() })
	return b
}

// A device that rejects the rate as an invalid value (EINVAL, ERANGE), as a
// chip with a few discrete rates does, still captures. The file keeps the
// device's own rate, which sets the period when the device paces its scans
// (its own trigger here): at 12.5 Hz, timestamps 0, 80 and 320 ms lost two
// scans (at the 100 Hz asked for it would be 23). The rejected file is not
// recorded, so Stop doesn't write it.
func TestBufferedRejectedRateIsNotFatal(t *testing.T) {
	for _, errno := range []error{syscall.EINVAL, syscall.ERANGE} {
		t.Run(errno.Error(), func(t *testing.T) {
			f := newFakeDev(t)
			f.set(t, "sampling_frequency", "12.5")
			before := snapshot(t, f.root)
			r := newRejecter(t, f.dir, errno, "sampling_frequency")
			fd := newFeed()
			b := newBufferedWith(t, f, r, fd, 100, accel(1)...)

			assert.Equal(t, "1", f.get(t, "buffer/enable"))
			assert.Equal(t, "acc-dev0", f.get(t, "trigger/current_trigger"))
			assert.Equal(t, "12.5", f.get(t, "sampling_frequency"))
			rejected := b.RejectedRates()
			require.Len(t, rejected, 1)
			assert.Equal(t, "sampling_frequency", filepath.Base(rejected[0].File))
			assert.ErrorIs(t, rejected[0].Err, errno)
			rejected[0].File = "changed"
			assert.Equal(t, "sampling_frequency", filepath.Base(b.RejectedRates()[0].File), "a copy")
			assert.True(t, b.CountsOverruns())

			b.Start(context.Background())
			f.clk.Advance(400 * time.Millisecond)
			fd.chunks <- scans(0, 80, 320)
			require.Eventually(t, func() bool { return b.Dropped() == 2 }, wait, tick)
			assert.Never(t, func() bool { return b.Dropped() != 2 }, 50*time.Millisecond, tick)

			require.NoError(t, b.Stop())
			assert.Equal(t, []string{"100"}, r.wrote(t, f.dir, "sampling_frequency"), "not written on restore")
			assert.Equal(t, before, snapshot(t, f.root))
		})
	}
}

// On the sampler's own hrtimer, the period is the hrtimer's rate even when
// the device rejected it: timestamps 0, 10 and 40 ms lost two scans.
func TestBufferedRejectedRateOnAnHrtimer(t *testing.T) {
	f := newFakeDev(t)
	f.set(t, "sampling_frequency", "12.5")
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, "bus", "iio", "devices", "trigger0")))
	td := f.trigger(t, "trigger2", hrtimerName)
	writeFile(t, filepath.Join(td, "sampling_frequency"), "100\n")
	r := newRejecter(t, f.dir, syscall.EINVAL, "sampling_frequency")
	fd := newFeed()
	b := newBufferedWith(t, f, r, fd, 100, accel(1)...)

	assert.Equal(t, hrtimerName, f.get(t, "trigger/current_trigger"))
	assert.Equal(t, "12.5", f.get(t, "sampling_frequency"))
	require.Len(t, b.RejectedRates(), 1)
	b.Start(context.Background())
	f.clk.Advance(200 * time.Millisecond)
	fd.chunks <- scans(0, 10, 40)
	require.Eventually(t, func() bool { return b.Dropped() == 2 }, wait, tick)
	require.NoError(t, b.Stop())
	assert.Equal(t, "12.5", f.get(t, "sampling_frequency"))
}

// With a frequency file per type, each is handled on its own: the one that
// rejects the rate keeps its value and is not restored, the other is set
// and restored.
func TestBufferedRejectedRatePerType(t *testing.T) {
	f := newFakeDev(t)
	require.NoError(t, os.Remove(filepath.Join(f.dir, "sampling_frequency")))
	f.set(t, "in_accel_sampling_frequency", "7")
	f.set(t, "in_temp_sampling_frequency", "3")
	before := snapshot(t, f.root)
	r := newRejecter(t, f.dir, syscall.EINVAL, "in_accel_sampling_frequency")
	b := newBufferedWith(t, f, r, newFeed(), 50, append(accel(1), scaled("t", "temp", 1))...)

	assert.Equal(t, "1", f.get(t, "buffer/enable"))
	assert.Equal(t, "7", f.get(t, "in_accel_sampling_frequency"))
	assert.Equal(t, "50", f.get(t, "in_temp_sampling_frequency"))
	rejected := b.RejectedRates()
	require.Len(t, rejected, 1)
	assert.Equal(t, "in_accel_sampling_frequency", filepath.Base(rejected[0].File))

	require.NoError(t, b.Stop())
	assert.Equal(t, []string{"50"}, r.wrote(t, f.dir, "in_accel_sampling_frequency"))
	assert.Equal(t, []string{"50", "3\n"}, r.wrote(t, f.dir, "in_temp_sampling_frequency"))
	assert.Equal(t, before, snapshot(t, f.root))
}

// A rate the device takes leaves nothing to report.
func TestBufferedAcceptedRateIsNotReported(t *testing.T) {
	f := newFakeDev(t)
	b, _ := newBuffered(t, f, newFeed(), 50, accel(1)...)
	assert.Empty(t, b.RejectedRates())
}

// Any other failure to write the rate (EACCES, ENOENT) still stops buffered
// capture, and the device is restored.
func TestBufferedOtherRateWriteErrorsFail(t *testing.T) {
	for _, errno := range []error{syscall.EACCES, syscall.ENOENT} {
		t.Run(errno.Error(), func(t *testing.T) {
			f := newFakeDev(t)
			before := snapshot(t, f.root)
			r := newRejecter(t, f.dir, errno, "sampling_frequency")
			cfg := f.config((&opener{rc: newFeed()}).open)
			cfg.Write = r.write
			_, err := sampler.NewBuffered(f.spec(100, accel(1)...), cfg, aggregate.New())
			require.ErrorIs(t, err, errno)
			assert.ErrorContains(t, err, "sampling_frequency")
			assert.Equal(t, before, snapshot(t, f.root))
		})
	}
}
