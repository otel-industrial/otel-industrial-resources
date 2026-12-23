package sampler

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
)

// Reader is satisfied by sysfs.Channel.
type Reader interface{ Read() (float64, error) }

// MultiReader is implemented by readers whose file holds several values.
// The poller reads each distinct File() once per tick and hands the values to every sibling.
type MultiReader interface {
	Reader
	File() string
	ReadAll() ([]float64, error)
	Pick(vals []float64) (float64, error)
}

type member struct {
	key string
	r   MultiReader
}

// readerSet is an immutable, pre-grouped view of the channels to sample.
type readerSet struct {
	keys   []string // single-value readers, sorted
	single map[string]Reader
	shared [][]member // one group per distinct multi-value file
}

func newReaderSet(chans map[string]Reader) *readerSet {
	rs := &readerSet{single: make(map[string]Reader)}
	byFile := make(map[string][]member)
	for key, r := range chans {
		if mr, ok := r.(MultiReader); ok && mr.File() != "" {
			byFile[mr.File()] = append(byFile[mr.File()], member{key, mr})
			continue
		}
		rs.single[key] = r
		rs.keys = append(rs.keys, key)
	}
	sort.Strings(rs.keys)
	files := make([]string, 0, len(byFile))
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		g := byFile[f]
		sort.Slice(g, func(i, j int) bool { return g[i].key < g[j].key })
		rs.shared = append(rs.shared, g)
	}
	return rs
}

// Poller samples a set of channels for one device at a fixed rate into agg.
// A Poller cannot be restarted after Stop; make a new one.
type Poller struct {
	clock Clock
	agg   *aggregate.Aggregator
	rate  float64
	onErr func(key string, err error)
	set   atomic.Pointer[readerSet]

	mu     sync.Mutex // guards cancel and done
	cancel context.CancelFunc
	done   chan struct{}
}

// NewPoller returns a Poller; call Start to begin sampling. A rate of zero or
// less never polls. onErr may be nil.
func NewPoller(clock Clock, agg *aggregate.Aggregator, rate float64, chans map[string]Reader, onErr func(key string, err error)) *Poller {
	p := &Poller{clock: clock, agg: agg, rate: rate, onErr: onErr}
	p.set.Store(newReaderSet(chans))
	return p
}

// Start begins sampling until ctx is done or Stop is called. After either, a
// Poller does not run again. The ticker exists
// when Start returns. A second Start while running is ignored.
func (p *Poller) Start(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rate <= 0 || p.cancel != nil {
		return
	}
	d := time.Duration(float64(time.Second) / p.rate)
	if d <= 0 {
		d = 1
	}
	ctx, p.cancel = context.WithCancel(ctx)
	p.done = make(chan struct{})
	tk := p.clock.NewTicker(d)
	go p.run(ctx, tk, p.done)
}

// SetReaders replaces the channels the poller samples, taking effect on the
// next tick. The ticker, and so the sampling phase, is untouched.
func (p *Poller) SetReaders(chans map[string]Reader) { p.set.Store(newReaderSet(chans)) }

// Stop ends sampling and waits for the goroutine to exit. It is safe to call
// before Start and more than once.
func (p *Poller) Stop() {
	p.mu.Lock()
	cancel, done := p.cancel, p.done
	p.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

func (p *Poller) run(ctx context.Context, tk Ticker, done chan struct{}) {
	defer close(done)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C():
			p.sample()
		}
	}
}

func (p *Poller) sample() {
	rs := p.set.Load()
	for _, key := range rs.keys {
		v, err := rs.single[key].Read()
		p.record(key, v, err)
	}
	for _, g := range rs.shared {
		vals, err := g[0].r.ReadAll()
		for _, m := range g {
			if err != nil {
				p.record(m.key, 0, err)
				continue
			}
			v, perr := m.r.Pick(vals)
			p.record(m.key, v, perr)
		}
	}
}

func (p *Poller) record(key string, v float64, err error) {
	if err != nil {
		if p.onErr != nil {
			p.onErr(key, err)
		}
		return
	}
	p.agg.Add(key, v)
}

// DeviceSpec is what to poll for one device.
type DeviceSpec struct {
	// Rate is the sampling rate in Hz. Zero or less means the scraper reads the
	// device once per scrape and no poller runs.
	Rate  float64
	Chans map[string]Reader
}

type running struct {
	p    *Poller
	rate float64
}

// Manager runs one Poller per device, keyed by device ID.
type Manager struct {
	clock Clock
	agg   *aggregate.Aggregator
	onErr func(key string, err error)

	mu      sync.Mutex
	closed  bool
	pollers map[string]running
}

// NewManager returns an empty Manager. onErr runs on poller goroutines while
// the Manager may hold its lock waiting for them to stop, so it must not call
// back into the Manager.
func NewManager(clock Clock, agg *aggregate.Aggregator, onErr func(key string, err error)) *Manager {
	return &Manager{clock: clock, agg: agg, onErr: onErr, pollers: make(map[string]running)}
}

// Sync starts pollers for new devices, stops those for removed devices or
// devices whose rate dropped to zero, and restarts those whose rate changed. A
// device whose rate is unchanged keeps its poller and ticker phase and gets the
// new readers (and key set) swapped in, so rediscovered paths, scale and offset
// take effect. Sync does nothing after Close.
func (m *Manager) Sync(devices map[string]DeviceSpec) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	for id, r := range m.pollers {
		if spec, ok := devices[id]; !ok || spec.Rate <= 0 {
			r.p.Stop()
			delete(m.pollers, id)
		}
	}
	for id, spec := range devices {
		if spec.Rate <= 0 {
			continue
		}
		if r, ok := m.pollers[id]; ok {
			if r.rate == spec.Rate {
				r.p.SetReaders(spec.Chans)
				continue
			}
			r.p.Stop()
		}
		p := NewPoller(m.clock, m.agg, spec.Rate, spec.Chans, m.onErr)
		p.Start(context.Background())
		m.pollers[id] = running{p: p, rate: spec.Rate}
	}
}

// Close stops every poller and waits for them. Later Syncs do nothing.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for id, r := range m.pollers {
		r.p.Stop()
		delete(m.pollers, id)
	}
}
