//go:build linux

package sysfssensorsreceiver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"sync"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/scraper/scrapererror"
	"go.uber.org/zap"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

// sysfsScraper discovers channels on every scrape, polls IIO devices between
// scrapes, and reports per-interval statistics.
type sysfsScraper struct {
	cfg    *Config
	logger *zap.Logger
	clock  sampler.Clock
	agg    *aggregate.Aggregator
	mgr    *sampler.Manager
	mb     *metadata.MetricsBuilder

	// pollErrs collects poller read errors between scrapes. Pollers report
	// them while the Manager may hold its lock, so recording one never calls
	// back into the Manager.
	errMu    sync.Mutex
	pollErrs map[string]pollErr
}

// pollErr is the read errors of one channel since the last scrape.
type pollErr struct {
	n    int
	last error
}

func newSysfsScraper(cfg *Config, settings receiver.Settings, clock sampler.Clock) *sysfsScraper {
	s := &sysfsScraper{
		cfg:      cfg,
		logger:   settings.Logger,
		clock:    clock,
		agg:      aggregate.New(),
		mb:       metadata.NewMetricsBuilder(cfg.MetricsBuilderConfig, settings),
		pollErrs: map[string]pollErr{},
	}
	s.mgr = sampler.NewManager(clock, s.agg, s.recordPollErr)
	return s
}

func (*sysfsScraper) start(context.Context, component.Host) error { return nil }

// shutdown stops every poller and waits for them.
func (s *sysfsScraper) shutdown(context.Context) error {
	s.mgr.Close()
	return nil
}

func (s *sysfsScraper) recordPollErr(key string, err error) {
	s.logger.Debug("Failed to read a sensor channel", zap.String("channel", key), zap.Error(err))
	s.errMu.Lock()
	defer s.errMu.Unlock()
	pe := s.pollErrs[key]
	pe.n++
	pe.last = err
	s.pollErrs[key] = pe
}

// drainPollErrs returns one error per channel a poller failed to read since
// the last call, in key order.
func (s *sysfsScraper) drainPollErrs() []error {
	s.errMu.Lock()
	m := s.pollErrs
	s.pollErrs = map[string]pollErr{}
	s.errMu.Unlock()

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	errs := make([]error, 0, len(keys))
	for _, k := range keys {
		errs = append(errs, fmt.Errorf("%s: %d failed reads, last: %w", k, m[k].n, m[k].last))
	}
	return errs
}

// aggKey is a channel's key in the aggregator. hw.id is unique within a
// subsystem, so the subsystem keeps hwmon and IIO channels apart.
func aggKey(c sysfs.Channel) string { return string(c.Subsystem) + ":" + c.ID }

// selection is a discovered channel the configuration keeps.
type selection struct {
	c     sysfs.Channel
	stats []string
	// state is the channel's hw.state from its alarm and fault flags, valid
	// when hasState.
	state    metadata.AttributeHwState
	hasState bool
}

func (s *sysfsScraper) scrape(context.Context) (pmetric.Metrics, error) {
	var errs []error
	// Discovery reruns on every scrape: devices come and go, and drivers can
	// change scale and offset.
	chs, err := sysfs.Discover(s.cfg.RootPath, s.cfg.Hwmon.Enabled, s.cfg.IIO.Enabled)
	if err != nil {
		errs = append(errs, err)
	}

	e := emitter{mb: s.mb, ts: pcommon.NewTimestampFromTime(s.clock.Now())}
	files := fileCache{}
	specs := map[string]sampler.DeviceSpec{}
	var selected []selection
	for _, c := range chs {
		inst, ok := instrumentOf(c)
		if !ok || !s.cfg.selected(c) {
			continue
		}
		rule := s.cfg.ruleFor(c)
		sel := selection{c: c, stats: statistics(c, rule)}
		// Flags are read before the value: a channel whose _fault is set has
		// no valid reading, and hw.status failed already reports it, so its
		// value is not read (a dead sensor would otherwise fail every scrape).
		var faulted bool
		if len(c.Alarms) > 0 {
			var active []string
			var aerrs []error
			active, sel.hasState, aerrs = readFlags(c)
			sel.state = stateOf(active)
			faulted = slices.Contains(active, "fault")
			errs = append(errs, aerrs...)
		}
		selected = append(selected, sel)
		if faulted {
			continue
		}

		switch inst {
		case instStats:
			if rate := s.sampleRate(c, rule); rate > 0 {
				// One poller per device and rate. Sync swaps the fresh
				// channels into a running poller.
				dev := string(c.Subsystem) + ":" + deviceID(c) + "@" + strconv.FormatFloat(rate, 'g', -1, 64)
				spec, ok := specs[dev]
				if !ok {
					spec = sampler.DeviceSpec{Rate: rate, Chans: map[string]sampler.Reader{}}
					specs[dev] = spec
				}
				spec.Chans[aggKey(c)] = c
				continue
			}
			// hwmon chips cache readings on their own update interval, and
			// IIO at sample_rate 0 is read once per scrape.
			if v, err := files.read(c); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.ID, err))
			} else {
				s.agg.Add(aggKey(c), v)
			}
		case instLatest, instCumulative:
			if v, err := files.read(c); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.ID, err))
			} else {
				e.value(c, v)
			}
		}
	}

	// Sync stops the pollers of devices that are gone and waits for them, so
	// their last samples and errors are in this scrape.
	s.mgr.Sync(specs)
	snap := s.agg.Snapshot()
	errs = append(errs, s.drainPollErrs()...)

	for _, sel := range selected {
		c := sel.c
		if st, ok := snap[aggKey(c)]; ok {
			e.stats(c, st, sel.stats)
		}
		for _, l := range c.Limits {
			if v, err := c.ReadLimit(l); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.ID, err))
			} else {
				e.limit(c, l.Kind, v)
			}
		}
		if sel.hasState {
			e.status(c, sel.state)
		}
	}

	md := s.mb.Emit()
	rewriteUnits(md)
	if len(errs) > 0 {
		err := errors.Join(errs...)
		s.logger.Debug("Scrape had errors", zap.Error(err))
		// Failed counts the errors (failed reads), not data points.
		return md, scrapererror.NewPartialScrapeError(err, len(errs))
	}
	return md, nil
}

// fileCache holds the multi-value files (IIO quaternions) read during one
// scrape, so the sibling channels of a file get values from one read, the
// same hardware sample, as the poller does.
type fileCache map[string]fileRead

type fileRead struct {
	vals []float64
	err  error
}

func (fc fileCache) read(c sysfs.Channel) (float64, error) {
	f := c.File()
	if f == "" {
		return c.Read()
	}
	r, ok := fc[f]
	if !ok {
		r.vals, r.err = c.ReadAll()
		fc[f] = r
	}
	if r.err != nil {
		return 0, r.err
	}
	return c.Pick(r.vals)
}

// sampleRate is the polling rate of an IIO channel: the matching device
// rule's, else iio.sample_rate. hwmon is never polled. Buffered capture is
// not implemented yet, so a device in buffered mode is polled.
func (s *sysfsScraper) sampleRate(c sysfs.Channel, rule *DeviceRule) float64 {
	if c.Subsystem != sysfs.IIO {
		return 0
	}
	if rule != nil && rule.SampleRate > 0 {
		return rule.SampleRate
	}
	return s.cfg.IIO.SampleRate
}

// readFlags reads a channel's alarm and fault flags and returns the kinds
// that are set. A flag that can't be read is left out and reported. ok is
// false when none can be read, since then the state is unknown.
func readFlags(c sysfs.Channel) (active []string, ok bool, errs []error) {
	for _, a := range c.Alarms {
		set, err := sysfs.ReadAlarm(a)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", c.ID, err))
		case set:
			active = append(active, a.Kind)
		}
	}
	return active, len(errs) < len(c.Alarms), errs
}
