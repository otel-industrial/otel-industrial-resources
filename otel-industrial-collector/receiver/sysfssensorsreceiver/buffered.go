//go:build linux

package sysfssensorsreceiver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

// bufferedFallbackMsg is logged once per device appearance when buffered
// capture can't start, or stops on a read error.
const bufferedFallbackMsg = "IIO buffered capture unavailable, polling the device instead"

// restoreFailedMsg is logged when a stopped sampler can't restore a file.
const restoreFailedMsg = "Failed to restore IIO device state"

// skippedChannelsMsg is logged at DEBUG once per sampler start, naming the
// channels of the device that are neither captured nor read, other than
// those in skippedRuleMsg.
const skippedChannelsMsg = "Channels of a buffered IIO device are not read while its buffer is enabled"

// skippedRuleMsg is logged at INFO once per sampler start, naming the stats
// channels a buffered rule matched that can't be captured (no scan element,
// or a processed value): the configuration asked for something it can't
// have.
const skippedRuleMsg = "Channels a buffered rule matched can't be captured and are not read while the buffer is enabled"

// rateRejectedMsg is logged at WARN once per sampler start for each
// frequency file that rejected the rate as an invalid value. Capture runs
// anyway, at the rate the device keeps.
const rateRejectedMsg = "An IIO device rejected the sample rate, so it keeps its own rate and buffered capture continues"

// bufKey is the key of a channel's device among buffered devices.
func bufKey(c sysfs.Channel) string { return string(c.Subsystem) + ":" + deviceID(c) }

// bufDevice is a device in buffered mode, as discovered in one scrape.
type bufDevice struct {
	id       string // hw.id device part
	dir      string // the device's sysfs directory, iio:deviceN
	print    devPrint
	rate     float64 // the highest rate among the channels its rule put in buffered mode
	chans    []sampler.BufferedChannel
	captured []sysfs.Channel // the channels in chans
	// explicit are the stats channels the rule put in buffered mode. When
	// none of the device's channels can be captured they are tried anyway,
	// so the fallback WARN names the reason (no buffer support, no raw
	// value).
	explicit []sampler.BufferedChannel
	polled   []polledChannel // stats channels at a rate above 0, to poll on fallback
	skipped  []string        // hw.id of the channels not captured, which aren't read while it runs
	missed   []string        // hw.id of the channels in explicit that are not captured
}

type polledChannel struct {
	c    sysfs.Channel
	rate float64
}

// bufRunning is a running buffered sampler.
type bufRunning struct {
	b     *sampler.Buffered
	print devPrint
	rate  float64
	id    string
	chans []sysfs.Channel // captured, for samples.dropped
}

// devPrint identifies one appearance of a device: its sysfs directory and
// its device node. A replug makes a new node file, so a device that failed
// is tried again when it comes back.
type devPrint struct {
	dir  string
	node os.FileInfo // nil when the node can't be stat'ed
}

func (p devPrint) same(q devPrint) bool {
	if p.dir != q.dir || (p.node == nil) != (q.node == nil) {
		return false
	}
	return p.node == nil || os.SameFile(p.node, q.node)
}

func (s *sysfsScraper) printOf(dir string) devPrint {
	fi, err := os.Stat(filepath.Join(s.cfg.DevPath, filepath.Base(dir)))
	if err != nil {
		fi = nil
	}
	return devPrint{dir: dir, node: fi}
}

// addBuffered adds a channel of a device in buffered mode. A stats channel
// with a scan element and a raw value joins the capture, whichever rule
// matched it. Any other channel can't be read while the buffer is on, so it
// is skipped while the sampler runs.
func addBuffered(devs map[string]*bufDevice, key string, rate float64, sel selection, explicit bool) {
	c := sel.c
	d, ok := devs[key]
	if !ok {
		d = &bufDevice{id: deviceID(c), dir: c.DeviceDir, rate: rate}
		devs[key] = d
	}
	if sel.inst == instStats && sel.rate > 0 {
		d.polled = append(d.polled, polledChannel{c: c, rate: sel.rate})
	}
	if sel.inst != instStats {
		d.skipped = append(d.skipped, c.ID)
		return
	}
	bc := sampler.BufferedChannel{Key: aggKey(c), Scan: c.ScanKey(), Convert: rawConversion(c)}
	if explicit {
		d.explicit = append(d.explicit, bc)
	}
	if bc.Convert == nil || !hasScanElement(c) {
		if explicit {
			d.missed = append(d.missed, c.ID)
		} else {
			d.skipped = append(d.skipped, c.ID)
		}
		return
	}
	d.chans = append(d.chans, bc)
	d.captured = append(d.captured, c)
}

// toCapture is what the device's sampler captures; see explicit.
func (d *bufDevice) toCapture() []sampler.BufferedChannel {
	if len(d.chans) == 0 {
		return d.explicit
	}
	return d.chans
}

// hasScanElement reports whether the device has a scan element for c.
func hasScanElement(c sysfs.Channel) bool {
	name, _, _ := strings.Cut(c.ScanKey(), "#")
	_, err := os.Stat(filepath.Join(c.DeviceDir, "scan_elements", "in_"+name+"_en"))
	return err == nil
}

// rawConversion converts a channel's raw scan values, or is nil for a
// processed channel (read from _input), which has no raw value to convert;
// a device whose rule puts such a channel in buffered mode can't capture.
func rawConversion(c sysfs.Channel) func(float64) float64 {
	if strings.HasSuffix(c.ValueFile, "_input") {
		return nil
	}
	return c.Convert
}

func (d *bufDevice) poll(specs map[string]sampler.DeviceSpec) {
	for _, p := range d.polled {
		addPolled(specs, p.c, p.rate)
	}
}

// syncBuffered starts, keeps, restarts and stops the buffered samplers so
// they match this scrape's devices, and returns the keys of the devices
// whose sampler runs. The caller polls or reads the other devices.
//
//   - A running sampler keeps going while its device node, rate and scan
//     elements stay the same, and gets the fresh conversions (scale and
//     offset). Otherwise it is stopped, which restores the device, and
//     started again.
//   - A sampler that stopped on a read error is stopped (restoring the
//     device), and the device falls back.
//   - A device whose sampler can't start falls back.
//   - A device that fell back is polled, with one WARN, until it comes back
//     with a new node (a replug) or disappears; it is not retried every
//     scrape.
//   - A device that is gone stops its sampler.
//
// specs holds the pollers of the other devices; the devices that fall back
// are added to it, so that the Manager can be synced before a sampler
// starts.
func (s *sysfsScraper) syncBuffered(devs map[string]*bufDevice, specs map[string]sampler.DeviceSpec) map[string]bool {
	s.bufMu.Lock()
	defer s.bufMu.Unlock()
	running := map[string]bool{}
	if s.bufClosed {
		return running
	}
	for key, r := range s.running {
		if _, ok := devs[key]; !ok {
			s.stopBuffered(key, r)
		}
	}
	for key := range s.failed {
		if _, ok := devs[key]; !ok {
			delete(s.failed, key)
		}
	}

	var attempt []string
	for _, key := range slices.Sorted(maps.Keys(devs)) {
		d := devs[key]
		d.print = s.printOf(d.dir)
		if r, ok := s.running[key]; ok {
			if err := r.b.Err(); err != nil {
				s.stopBuffered(key, r)
				s.fallBack(key, d, err, specs)
				continue
			}
			if r.print.same(d.print) && r.rate == d.rate && r.b.SetChannels(d.toCapture()) {
				r.chans = d.captured
				running[key] = true
				continue
			}
			s.stopBuffered(key, r)
		}
		if p, ok := s.failed[key]; ok {
			if p.same(d.print) {
				d.poll(specs)
				continue
			}
			delete(s.failed, key)
		}
		attempt = append(attempt, key)
	}
	if len(attempt) == 0 {
		return running
	}

	// Stop the pollers of the devices about to capture: a sysfs read of a
	// device whose buffer is on fails with EBUSY.
	s.mgr.Sync(specs)
	cfg := sampler.BufferedConfig{
		Root:     s.cfg.RootPath,
		DevPath:  s.cfg.DevPath,
		ConfigFS: filepath.Join(s.cfg.RootPath, "kernel", "config"),
		Open:     s.openDev,
		Write:    s.writeDev,
		Clock:    s.clock,
	}
	for _, key := range attempt {
		d := devs[key]
		b, err := sampler.NewBuffered(sampler.BufferedSpec{DeviceDir: d.dir, Rate: d.rate, Chans: d.toCapture()}, cfg, s.agg)
		if err != nil {
			s.fallBack(key, d, err, specs)
			continue
		}
		b.Start(context.Background())
		s.running[key] = &bufRunning{b: b, print: d.print, rate: d.rate, id: d.id, chans: d.captured}
		running[key] = true
		for _, rj := range b.RejectedRates() {
			s.logger.Warn(rateRejectedMsg, zap.String("device", d.id), zap.String("file", rj.File),
				zap.Float64("rate", d.rate), zap.Error(rj.Err))
		}
		if len(d.missed) > 0 {
			s.logger.Info(skippedRuleMsg, zap.String("device", d.id), zap.Strings("channels", d.missed))
		}
		if len(d.skipped) > 0 {
			s.logger.Debug(skippedChannelsMsg, zap.String("device", d.id), zap.Strings("channels", d.skipped))
		}
	}
	return running
}

// fallBack logs why a device can't capture, remembers it so it is not
// retried until it comes back, and polls it. bufMu must be held.
func (s *sysfsScraper) fallBack(key string, d *bufDevice, err error, specs map[string]sampler.DeviceSpec) {
	s.logger.Warn(bufferedFallbackMsg, zap.String("device", d.id), zap.Error(err))
	s.failed[key] = d.print
	d.poll(specs)
}

// stopBuffered stops a sampler, which restores its device, and keeps its
// dropped count. bufMu must be held; the sampler's read loop never takes
// it. A file that is gone (ENOENT, or ENODEV from a driver being removed)
// is expected after an unplug, so when every failure is one of those it is
// logged at DEBUG.
func (s *sysfsScraper) stopBuffered(key string, r *bufRunning) {
	delete(s.running, key)
	err := r.b.Stop()
	s.droppedBase[key] += r.b.Dropped()
	if err != nil {
		lvl := zapcore.WarnLevel
		if allGone(err) {
			lvl = zapcore.DebugLevel
		}
		s.logger.Log(lvl, restoreFailedMsg, zap.String("device", r.id), zap.Error(err))
	}
}

// allGone reports whether every error in err's tree, through joins and
// single wraps, is a missing file or device.
func allGone(err error) bool {
	switch u := err.(type) {
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if !allGone(e) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return allGone(u.Unwrap())
	}
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENODEV)
}

// closeBuffered stops every buffered sampler and keeps later scrapes from
// starting one. It returns the devices it could not restore.
func (s *sysfsScraper) closeBuffered() error {
	s.bufMu.Lock()
	s.bufClosed = true
	running := s.running
	s.running = map[string]*bufRunning{}
	s.bufMu.Unlock()

	var errs []error
	for _, key := range slices.Sorted(maps.Keys(running)) {
		r := running[key]
		if err := r.b.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.id, err))
		}
	}
	return errors.Join(errs...)
}

// emitDropped reports, on every captured channel of a running sampler whose
// scans carry timestamps, the scans the device lost to overruns. The count
// is cumulative over the receiver's life: what earlier samplers of the
// device counted is kept in droppedBase, so it never goes down.
func (s *sysfsScraper) emitDropped(e emitter) {
	s.bufMu.Lock()
	defer s.bufMu.Unlock()
	for key, r := range s.running {
		if !r.b.CountsOverruns() {
			continue
		}
		n := s.droppedBase[key] + r.b.Dropped()
		for _, c := range r.chans {
			e.dropped(c, n)
		}
	}
}
