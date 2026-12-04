//go:build linux

package sampler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/iiobuf"
)

const (
	// scanBatch is how many scans one read asks for.
	scanBatch = 64
	// minBufferLength is the fewest scans the kernel buffer holds. It is
	// sized to hold one second of scans at higher rates (see bufferLength).
	minBufferLength = 64
	// overrunFactor is how many expected periods a gap between scan
	// timestamps may span before it counts as lost scans.
	overrunFactor = 1.5
	// hrtimerPrefix names the iio-trig-hrtimer triggers the sampler creates.
	hrtimerPrefix = "sysfssensors-"
)

// BufferedChannel is one channel to capture from a device's buffer.
type BufferedChannel struct {
	// Key is the channel's key in the aggregator.
	Key string
	// Scan is the channel's key in a decoded scan (iiobuf.Layout.Decode):
	// the scan element's name, or "<name>#<i>" for value i of a repeated
	// element. The name is the scan_elements/in_<name>_en file body.
	Scan string
	// Convert turns a raw scan value into the channel's unit.
	Convert func(raw float64) float64
}

// BufferedSpec is what to capture from one IIO device.
type BufferedSpec struct {
	// DeviceDir is the device's sysfs directory, named iio:deviceN, which is
	// also the name of its node under the dev path.
	DeviceDir string
	// Rate is the sampling rate in Hz, above 0.
	Rate  float64
	Chans []BufferedChannel
}

// BufferedConfig is where the sampler finds the system's files.
type BufferedConfig struct {
	// Root is the sysfs root; triggers are listed under bus/iio/devices.
	Root string
	// DevPath is where the device nodes are.
	DevPath string
	// ConfigFS is where configfs is mounted, for creating hrtimer triggers.
	ConfigFS string
	// Open opens the device node. Nil opens it read-only with os.OpenFile,
	// which uses Go's poller, so closing the file ends a blocked read.
	Open func(path string) (io.ReadCloser, error)
	// Write writes b to an existing sysfs file in one write. Nil opens the
	// file write-only, without creating it.
	Write func(path string, b []byte) error
	// Clock measures the time between reads, which bounds how many scans
	// can have been lost. Nil uses RealClock.
	Clock Clock
}

type target struct {
	key     string
	convert func(raw float64) float64
}

// convSet maps a decoded scan key to the channels it feeds.
type convSet map[string][]target

// Buffered captures one IIO device through its buffer: it enables the scan
// elements, sets a trigger and enables the buffer, then reads whole scans
// from the device node, decodes and converts them, and adds them to the
// aggregator. Every sysfs file it changes is recorded first and restored on
// Stop, or as soon as NewBuffered fails. A Buffered cannot be restarted after
// Stop; make a new one.
type Buffered struct {
	agg      *aggregate.Aggregator
	clock    Clock
	length   int            // buffer/length, in scans
	hasTS    bool           // a timestamp element is enabled
	node     string         // iio:deviceN
	layout   iiobuf.Layout  // of the enabled elements
	repeats  map[string]int // data elements (no timestamp) and their repeat counts
	names    []string       // data element names, sorted
	period   float64        // expected nanoseconds between scans, or 0 when unknown
	r        io.ReadCloser  // the device node
	rec      StateRecorder  // every sysfs write
	trigger  string         // configfs directory of an hrtimer trigger it created, or ""
	rejected []RejectedRate // set by NewBuffered, then read-only
	convs    atomic.Pointer[convSet]

	dropped   atomic.Int64 // scans lost to overruns, cumulative
	stopping  atomic.Bool  // set before the node is closed on purpose
	closeOnce sync.Once

	mu      sync.Mutex // guards the fields below
	started bool
	stopped bool
	done    chan struct{} // closed when the read loop exits
	unwatch func() bool   // stops the context watch
	err     error         // the read error that ended the loop
}

// NewBuffered prepares a device for buffered capture. It checks that every
// channel has a scan element and that the buffer is not in use, opens the
// device node, and then, recording each file before writing it: turns off
// scan elements others left on (they would change the layout), turns on the
// channels' elements and the timestamp, writes the rate to the device's
// frequency file, selects a trigger, sets buffer/length and enables
// buffer/enable.
//
// The frequency file is the first the device has of sampling_frequency,
// in_sampling_frequency (shared by all channels), and
// in_<type>_sampling_frequency for each captured type (shared by type; all
// of these are written). A file that rejects the rate as an invalid value
// (EINVAL or ERANGE), as a chip with a few discrete rates does, keeps the
// device's own rate: capture goes on, the file is not recorded, and
// RejectedRates reports it. Any other write error fails.
//
// The trigger is the current one if it is set and listed under
// <Root>/bus/iio/devices/trigger*; else the device's own (named
// "<name>-dev<N>" for iio:deviceN, or else starting with "<name>-"); else an
// iio-trig-hrtimer it creates in <ConfigFS>/iio/triggers/hrtimer and runs at
// the rate. A device with no trigger directory fills its buffer by itself.
//
// The expected period between scans, which overrun counting needs, comes
// from the trigger's sampling_frequency (a kept trigger that has one) or
// the rate (an hrtimer). Otherwise the device paces its own scans, and the
// period comes from its frequency file read back after the write, since a
// driver may round the rate, keep its own, or reject it. With no frequency
// to read, the period is unknown and no overruns are counted
// (CountsOverruns).
//
// A buffer that is already enabled means another user, so NewBuffered fails,
// unless it runs on this sampler's own hrtimer (current_trigger names it, or
// its configfs directory exists): that is left by a collector that crashed,
// and is reset (buffer off, no trigger, every element off) before the
// writes above. Those reset writes are not recorded, since the state from
// before the crash is lost; Stop restores to the reset state.
//
// On any error the device is restored and the node closed, and the error
// says why, so the caller can poll the device instead.
func NewBuffered(spec BufferedSpec, cfg BufferedConfig, agg *aggregate.Aggregator) (*Buffered, error) {
	if !(spec.Rate > 0) {
		return nil, fmt.Errorf("sampler: buffered capture needs a sample rate above 0, got %v", spec.Rate)
	}
	names, err := elementNames(spec.Chans)
	if err != nil {
		return nil, err
	}
	// Work through the resolved directory: the bus entry is a link that
	// goes away before the device's files do. A device replugged at the same
	// /sys/devices path resolves to the same directory, so the old sampler's
	// Stop writes its originals onto the new device before a new sampler
	// records it. Those originals are usually the driver's defaults, which
	// the new device starts with anyway.
	dir, err := filepath.EvalSymlinks(spec.DeviceDir)
	if err != nil {
		return nil, fmt.Errorf("sampler: %w", err)
	}
	all, elems, err := scanElements(dir, names)
	if err != nil {
		return nil, err
	}
	layout, err := iiobuf.NewLayout(elems)
	if err != nil {
		return nil, fmt.Errorf("sampler: %s: %w", dir, err)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = RealClock()
	}
	b := &Buffered{
		rec:     StateRecorder{write: cfg.Write},
		agg:     agg,
		clock:   clock,
		length:  bufferLength(spec.Rate),
		node:    filepath.Base(dir),
		layout:  layout,
		repeats: map[string]int{},
		names:   names,
	}
	for _, e := range elems {
		b.hasTS = b.hasTS || e.IsTimestamp
		if !e.IsTimestamp {
			b.repeats[e.Key] = e.Type.Repeat
		}
	}
	convs, err := b.convSet(spec.Chans)
	if err != nil {
		return nil, err
	}
	b.convs.Store(&convs)

	enable := filepath.Join(dir, "buffer", "enable")
	on, err := readTrim(enable)
	if err != nil {
		return nil, fmt.Errorf("sampler: no buffer support: %w", err)
	}
	leftover := on != "0"
	if leftover && !b.ownsCapture(dir, cfg) {
		return nil, fmt.Errorf("sampler: %s: the buffer is already enabled, so the device is in use", dir)
	}

	// Open the node before writing anything, so a node the collector may not
	// open (EACCES) leaves the device as it was.
	open := cfg.Open
	if open == nil {
		open = openNode
	}
	if b.r, err = open(filepath.Join(cfg.DevPath, b.node)); err != nil {
		return nil, fmt.Errorf("sampler: open %s: %w", b.node, err)
	}
	if leftover {
		if err := b.resetLeftover(dir, cfg, all); err != nil {
			return nil, errors.Join(err, b.release())
		}
	}
	if err := b.prepare(dir, cfg, spec.Rate, all, elems); err != nil {
		return nil, errors.Join(err, b.release())
	}
	return b, nil
}

// hrtimerName names the iio-trig-hrtimer the sampler creates for a node.
func hrtimerName(node string) string { return hrtimerPrefix + strings.ReplaceAll(node, ":", "-") }

func hrtimerDir(cfg BufferedConfig, node string) string {
	return filepath.Join(cfg.ConfigFS, "iio", "triggers", "hrtimer", hrtimerName(node))
}

// ownsCapture reports whether an enabled buffer is this sampler's own,
// left by a collector that crashed: it runs on, or there is, the sampler's
// hrtimer for the device.
func (b *Buffered) ownsCapture(dir string, cfg BufferedConfig) bool {
	return readLine(filepath.Join(dir, "trigger", "current_trigger")) == hrtimerName(b.node) ||
		exists(hrtimerDir(cfg, b.node))
}

// resetLeftover turns off a crashed collector's capture without recording
// it, and marks its hrtimer for removal on Stop.
func (b *Buffered) resetLeftover(dir string, cfg BufferedConfig, all []string) error {
	writes := [][2]string{{filepath.Join(dir, "buffer", "enable"), "0"}}
	if cur := filepath.Join(dir, "trigger", "current_trigger"); exists(cur) {
		writes = append(writes, [2]string{cur, "\n"})
	}
	for _, name := range all {
		writes = append(writes, [2]string{filepath.Join(dir, "scan_elements", "in_"+name+"_en"), "0"})
	}
	for _, w := range writes {
		if err := b.rec.writeFile(w[0], []byte(w[1])); err != nil {
			return fmt.Errorf("sampler: reset a leftover capture: %w", err)
		}
	}
	if exists(hrtimerDir(cfg, b.node)) {
		b.trigger = hrtimerDir(cfg, b.node)
	}
	return nil
}

func openNode(path string) (io.ReadCloser, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// elementNames returns the sorted, distinct scan element names the channels
// need, and checks that each channel has a conversion.
func elementNames(chans []BufferedChannel) ([]string, error) {
	if len(chans) == 0 {
		return nil, errors.New("sampler: no channels to capture")
	}
	var names []string
	for _, c := range chans {
		if c.Convert == nil {
			return nil, fmt.Errorf("sampler: channel %s (%s) has no raw value conversion", c.Key, c.Scan)
		}
		name, _, _ := strings.Cut(c.Scan, "#")
		names = append(names, name)
	}
	sort.Strings(names)
	return slices.Compact(names), nil
}

// scanElements lists the device's scan elements. It returns the name of
// every element with an _en file, sorted, and the parsed elements for want
// plus the timestamp, when the device has one.
func scanElements(dir string, want []string) (all []string, elems []iiobuf.ScanElement, err error) {
	sdir := filepath.Join(dir, "scan_elements")
	entries, err := os.ReadDir(sdir)
	if err != nil {
		return nil, nil, fmt.Errorf("sampler: no buffer support: %w", err)
	}
	has := map[string]bool{}
	for _, e := range entries { // ReadDir sorts, so all is sorted
		body, ok := strings.CutPrefix(e.Name(), "in_")
		if body, ok2 := strings.CutSuffix(body, "_en"); ok && ok2 {
			all = append(all, body)
			has[body] = true
		}
	}
	need := slices.Clone(want)
	if has["timestamp"] {
		need = append(need, "timestamp")
	}
	for _, name := range need {
		if !has[name] {
			return nil, nil, fmt.Errorf("sampler: %s has no scan element %s", dir, name)
		}
		e, err := readElement(sdir, name)
		if err != nil {
			return nil, nil, err
		}
		elems = append(elems, e)
	}
	return all, elems, nil
}

func readElement(sdir, name string) (iiobuf.ScanElement, error) {
	e := iiobuf.ScanElement{Key: name, IsTimestamp: name == "timestamp"}
	typ, err := readTrim(filepath.Join(sdir, "in_"+name+"_type"))
	if err != nil {
		return e, fmt.Errorf("sampler: %w", err)
	}
	if e.Type, err = iiobuf.ParseScanType(typ); err != nil {
		return e, fmt.Errorf("sampler: %s: %w", name, err)
	}
	path := filepath.Join(sdir, "in_"+name+"_index")
	idx, err := readTrim(path)
	if err == nil {
		e.Index, err = strconv.Atoi(idx)
	}
	if err != nil {
		return e, fmt.Errorf("sampler: %s: %w", path, err)
	}
	return e, nil
}

// convSet maps the channels to the scan keys of the layout, checking that a
// plain element is named alone and a repeated one as name#i with i in range.
func (b *Buffered) convSet(chans []BufferedChannel) (convSet, error) {
	cs := convSet{}
	for _, c := range chans {
		name, idx, repeated := strings.Cut(c.Scan, "#")
		n := b.repeats[name]
		i, err := strconv.Atoi(idx)
		ok := !repeated && n == 1 ||
			repeated && n > 1 && err == nil && strconv.Itoa(i) == idx && i >= 0 && i < n
		if !ok {
			return nil, fmt.Errorf("sampler: channel %s: %s is not a value of scan element %s (repeat %d)", c.Key, c.Scan, name, n)
		}
		cs[c.Scan] = append(cs[c.Scan], target{key: c.Key, convert: c.Convert})
	}
	return cs, nil
}

// prepare makes every write, in an order the kernel accepts: scan elements
// and trigger only change while the buffer is off, so buffer/enable is last.
func (b *Buffered) prepare(dir string, cfg BufferedConfig, rate float64, all []string, elems []iiobuf.ScanElement) error {
	on := map[string]bool{}
	for _, e := range elems {
		on[e.Key] = true
	}
	for _, name := range all {
		path := filepath.Join(dir, "scan_elements", "in_"+name+"_en")
		cur, err := readTrim(path)
		if err != nil {
			return fmt.Errorf("sampler: %w", err)
		}
		want := "0"
		if on[name] {
			want = "1"
		}
		if cur != want {
			if err := b.rec.Write(path, want); err != nil {
				return err
			}
		}
	}
	hz := strconv.FormatFloat(rate, 'f', -1, 64)
	files := frequencyFiles(dir, b.names)
	for _, freq := range files {
		if err := b.rec.Write(freq, hz); err != nil {
			if !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ERANGE) {
				return err
			}
			// The driver refused the value (a chip with a few discrete
			// rates, or a driver that can't set one). The file is
			// unchanged and not recorded, and capture runs at the rate the
			// device keeps.
			b.rejected = append(b.rejected, RejectedRate{File: freq, Err: err})
		}
	}
	period, err := b.selectTrigger(dir, cfg, hz, rate)
	if err != nil {
		return err
	}
	if period == 0 && len(files) > 0 {
		// The device paces its scans, at the rate it took: a driver may
		// round the rate it is given, or keep its own.
		period = periodOf(readLine(files[0]))
	}
	b.period = period
	if err := b.rec.Write(filepath.Join(dir, "buffer", "length"), strconv.Itoa(bufferLength(rate))); err != nil {
		return err
	}
	return b.rec.Write(filepath.Join(dir, "buffer", "enable"), "1")
}

// frequencyFiles returns the device's sampling frequency files: its
// sampling_frequency, else in_sampling_frequency (shared by all channels),
// else in_<type>_sampling_frequency for each type of the named elements
// that has one (shared by type).
func frequencyFiles(dir string, names []string) []string {
	for _, name := range []string{"sampling_frequency", "in_sampling_frequency"} {
		if path := filepath.Join(dir, name); exists(path) {
			return []string{path}
		}
	}
	var files []string
	for _, name := range names {
		path := filepath.Join(dir, "in_"+channelType(name)+"_sampling_frequency")
		if exists(path) && !slices.Contains(files, path) {
			files = append(files, path)
		}
	}
	return files
}

// channelType returns an element name's channel type, its leading lower
// case letters: accel for accel_x, voltage for voltage0.
func channelType(name string) string {
	if i := strings.IndexFunc(name, func(r rune) bool { return r < 'a' || r > 'z' }); i >= 0 {
		return name[:i]
	}
	return name
}

// periodOf parses a sampling_frequency value into nanoseconds between
// scans, or returns 0 when it is not a rate above 0.
func periodOf(hz string) float64 {
	if f, err := strconv.ParseFloat(hz, 64); err == nil && f > 0 {
		return 1e9 / f
	}
	return 0
}

// bufferLength is the kernel buffer's length in scans: one second at the
// rate, and at least minBufferLength.
func bufferLength(rate float64) int {
	return max(minBufferLength, int(math.Ceil(rate)))
}

// selectTrigger selects the trigger and returns the expected period in
// nanoseconds when the trigger sets it: a kept trigger's sampling_frequency,
// or an hrtimer's rate. It returns 0 when the device paces its own scans.
func (b *Buffered) selectTrigger(dir string, cfg BufferedConfig, hz string, rate float64) (float64, error) {
	cur := filepath.Join(dir, "trigger", "current_trigger")
	if !exists(cur) {
		return 0, nil // no trigger: the device fills its buffer itself (a hardware FIFO)
	}
	current, err := readTrim(cur)
	if err != nil {
		return 0, fmt.Errorf("sampler: %w", err)
	}
	triggers, err := listTriggers(cfg.Root)
	if err != nil {
		return 0, err
	}
	if tdir, ok := triggers[current]; ok && current != "" {
		// A kept trigger without a rate is taken to be the device's
		// data-ready trigger.
		return periodOf(readLine(filepath.Join(tdir, "sampling_frequency"))), nil
	}
	if own := ownTrigger(triggers, readLine(filepath.Join(dir, "name")), b.node); own != "" {
		return 0, b.rec.Write(cur, own)
	}
	return 1e9 / rate, b.createHrtimer(cur, cfg, hz)
}

// ownTrigger returns the device's own trigger: drivers name it
// "<name>-dev<N>" after iio:deviceN, or "<name>-<something>". The numbered
// name wins, since devices with the same name each have one. Prefix matches
// are taken in name order, and "" means none.
func ownTrigger(triggers map[string]string, name, node string) string {
	if name == "" {
		return ""
	}
	numbered := name + "-dev" + strings.TrimPrefix(node, "iio:device")
	if _, ok := triggers[numbered]; ok {
		return numbered
	}
	var names []string
	for t := range triggers {
		if strings.HasPrefix(t, name+"-") {
			names = append(names, t)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

// createHrtimer creates an iio-trig-hrtimer for the device through configfs,
// sets its rate (a sysfs attribute of the new trigger) and selects it. A
// directory left behind by a crash is reused. Stop removes it.
func (b *Buffered) createHrtimer(cur string, cfg BufferedConfig, hz string) error {
	name, path := hrtimerName(b.node), hrtimerDir(cfg, b.node)
	if err := os.Mkdir(path, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("sampler: no usable trigger, and creating an hrtimer trigger failed: %w", err)
	}
	b.trigger = path
	// The bus listed fine a moment ago, so a listing error here only adds
	// detail to the trigger not being found.
	triggers, err := listTriggers(cfg.Root)
	tdir, ok := triggers[name]
	if !ok {
		return errors.Join(fmt.Errorf("sampler: hrtimer trigger %s did not appear under %s", name, filepath.Join(cfg.Root, "bus", "iio", "devices")), err)
	}
	// The trigger's rate is not recorded: Stop removes the trigger.
	if err := b.rec.writeFile(filepath.Join(tdir, "sampling_frequency"), []byte(hz)); err != nil {
		return fmt.Errorf("sampler: %w", err)
	}
	return b.rec.Write(cur, name)
}

// listTriggers maps the name of each trigger on the IIO bus to its directory.
func listTriggers(root string) (map[string]string, error) {
	bus := filepath.Join(root, "bus", "iio", "devices")
	entries, err := os.ReadDir(bus)
	if err != nil {
		return nil, fmt.Errorf("sampler: %w", err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "trigger") {
			continue
		}
		dir := filepath.Join(bus, e.Name())
		if name := readLine(filepath.Join(dir, "name")); name != "" {
			out[name] = dir
		}
	}
	return out, nil
}

// Start begins reading until Stop is called or ctx is done. A second Start,
// or a Start after Stop, does nothing.
func (b *Buffered) Start(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.started || b.stopped {
		return
	}
	b.started = true
	b.done = make(chan struct{})
	b.unwatch = context.AfterFunc(ctx, b.halt)
	go b.run(b.done, b.clock.Now())
}

// halt ends the read loop: closing the node unblocks a waiting read.
func (b *Buffered) halt() {
	b.stopping.Store(true)
	b.closeOnce.Do(func() { _ = b.r.Close() })
}

// Stop ends reading, waits for the read loop, and restores the device:
// buffer/enable first, then every other file in reverse write order, then
// it removes an hrtimer trigger it created. It is safe before Start, and
// later calls do nothing and return nil.
func (b *Buffered) Stop() error {
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return nil
	}
	b.stopped = true
	done, unwatch := b.done, b.unwatch
	b.mu.Unlock()

	if unwatch != nil {
		unwatch()
	}
	b.halt()
	if done != nil {
		<-done
	}
	return b.release()
}

// release closes the node, restores every recorded file, and removes an
// hrtimer trigger it created. Only NewBuffered (before the Buffered is
// shared) and Stop (once, after the read loop exits) call it.
func (b *Buffered) release() error {
	b.halt()
	err := b.rec.Restore()
	if b.trigger != "" {
		if rerr := os.Remove(b.trigger); rerr != nil {
			err = errors.Join(err, fmt.Errorf("sampler: remove the hrtimer trigger: %w", rerr))
		}
		b.trigger = ""
	}
	return err
}

// Err returns the read error that ended capture, or nil. A device that
// fails this way stays as it is until Stop restores it.
func (b *Buffered) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

// CountsOverruns reports whether the sampler finds overruns: scans carry a
// timestamp and the expected period is known. Without both, Dropped is
// always 0.
func (b *Buffered) CountsOverruns() bool { return b.hasTS && b.period > 0 }

// RejectedRate is a frequency file that rejected the rate as an invalid
// value (EINVAL or ERANGE).
type RejectedRate struct {
	// File is the frequency file, which keeps the device's own rate.
	File string
	// Err is the write error.
	Err error
}

// RejectedRates returns the frequency files that rejected the rate, in the
// order they were written. Capture runs anyway, at the rate the device
// keeps; see NewBuffered.
func (b *Buffered) RejectedRates() []RejectedRate { return slices.Clone(b.rejected) }

// Dropped returns how many scans were lost to overruns since the sampler
// started.
func (b *Buffered) Dropped() int64 { return b.dropped.Load() }

// SetChannels swaps in new channels, such as rediscovered ones with a new
// scale, and takes effect from the next scan. It returns false, changing
// nothing, when the channels need different scan elements; the caller must
// then make a new Buffered.
func (b *Buffered) SetChannels(chans []BufferedChannel) bool {
	names, err := elementNames(chans)
	if err != nil || !slices.Equal(names, b.names) {
		return false
	}
	cs, err := b.convSet(chans)
	if err != nil {
		return false
	}
	b.convs.Store(&cs)
	return true
}

// run reads until the node is closed or fails. start is when Start ran,
// taken there so the first read's elapsed time doesn't depend on when the
// goroutine is scheduled.
func (b *Buffered) run(done chan struct{}, start time.Time) {
	defer close(done)
	size := b.layout.ScanBytes()
	buf := make([]byte, size*scanBatch)
	held := 0 // bytes of a partial scan carried to the next read
	o := overruns{
		period: b.period,
		// A reference scan may have waited in the buffer up to the
		// buffer's span before it was read, plus a few periods of latency.
		slack:  float64(b.length)*b.period + 3*b.period,
		nowRef: start,
	}
	for {
		n, err := b.r.Read(buf[held:])
		now := b.clock.Now()
		held += n
		whole := held - held%size
		for off := 0; off < whole; off += size {
			if ts, ok := b.add(buf[off : off+size]); ok && o.period > 0 {
				b.dropped.Add(o.observe(ts, now))
			}
		}
		held = copy(buf, buf[whole:held])
		if err != nil {
			if !b.stopping.Load() {
				b.mu.Lock()
				b.err = fmt.Errorf("sampler: read %s: %w", b.node, err)
				b.mu.Unlock()
			}
			return
		}
	}
}

// add decodes one scan into the aggregator and returns its timestamp.
func (b *Buffered) add(scan []byte) (int64, bool) {
	// Decode only fails on a short scan, and scan is exactly ScanBytes.
	// convSet checked every key against the layout, so each is in values.
	values, ts, hasTS, _ := b.layout.Decode(scan)
	for key, targets := range *b.convs.Load() {
		raw := values[key]
		for _, t := range targets {
			b.agg.Add(t.key, t.convert(float64(raw)))
		}
	}
	return ts, hasTS
}

// overruns counts the scans lost between scan timestamps, against a
// reference: a scan timestamp and a monotonic clock reading (Start, for the
// first scan). It belongs to the read loop.
//
// A gap of more than overrunFactor periods between consecutive scans counts
// round(gap/period) - 1 lost scans.
//
// IIO timestamps follow CLOCK_REALTIME by default, so an NTP step moves them
// by up to years. A timestamp before the previous one, or further past the
// reference's than the monotonic clock moved (plus slack), is a clock step:
// nothing is counted, and the reference moves to that scan. The check
// measures from the reference, not the previous read: after a stall the
// kernel buffer fills and drops the newest scans, the first read returns old
// scans with no gap, and the gap only shows in a later read, with little
// time since the read before. Comparing timestamp progress with clock
// progress is not thrown off by a device that runs a few percent fast,
// as a cap on the scan count would be.
//
// A forward step smaller than the slack can't be told from lost scans, so it
// counts up to about slack/period false drops, once per step.
type overruns struct {
	period, slack float64 // nanoseconds
	tsRef, last   int64
	nowRef        time.Time
	haveRef       bool
}

// observe takes a scan's timestamp and when it was read, and returns the
// scans newly counted as lost.
func (o *overruns) observe(ts int64, now time.Time) int64 {
	if !o.haveRef {
		o.tsRef, o.last, o.haveRef = ts, ts, true
		return 0
	}
	elapsed := float64(now.Sub(o.nowRef))
	if ts < o.last || float64(ts-o.tsRef) > elapsed+o.slack {
		o.tsRef, o.nowRef, o.last = ts, now, ts
		return 0
	}
	gap := float64(ts - o.last)
	o.last = ts
	if gap <= overrunFactor*o.period {
		return 0
	}
	return int64(math.Round(gap/o.period)) - 1
}

func readTrim(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

// readLine returns the trimmed contents of a file, or "" when it can't be
// read.
func readLine(path string) string {
	s, _ := readTrim(path)
	return s
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
