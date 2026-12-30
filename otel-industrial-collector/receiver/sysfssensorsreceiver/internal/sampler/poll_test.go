package sampler_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler/clocktest"
)

var epoch = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

const wait, tick = 5 * time.Second, 5 * time.Millisecond

// reader returns an increasing counter, or err when set.
type reader struct {
	n   atomic.Int64
	err error
}

func (r *reader) Read() (float64, error) {
	n := r.n.Add(1)
	if r.err != nil {
		return 0, r.err
	}
	return float64(n), nil
}

// multi is a MultiReader: one file shared by siblings, one value per position.
type multi struct {
	file    string
	pos     int
	reads   *atomic.Int64 // ReadAll calls, shared by siblings
	vals    []float64
	readErr error
	pickErr error
	singles atomic.Int64 // Read calls
	noFile  bool
}

func (m *multi) Read() (float64, error) { m.singles.Add(1); return 42, nil }
func (m *multi) File() string {
	if m.noFile {
		return ""
	}
	return m.file
}
func (m *multi) ReadAll() ([]float64, error) {
	m.reads.Add(1)
	if m.readErr != nil {
		return nil, m.readErr
	}
	return m.vals, nil
}
func (m *multi) Pick(vals []float64) (float64, error) {
	if m.pickErr != nil {
		return 0, m.pickErr
	}
	return vals[m.pos], nil
}

type errLog struct {
	mu   sync.Mutex
	errs map[string][]error
}

func (e *errLog) add(key string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.errs == nil {
		e.errs = map[string][]error{}
	}
	e.errs[key] = append(e.errs[key], err)
}

func (e *errLog) get(key string) []error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]error(nil), e.errs[key]...)
}

// counts accumulates Snapshot counts so a test can wait for N samples.
type counts struct {
	agg *aggregate.Aggregator
	mu  sync.Mutex
	m   map[string]int64
	sum map[string]float64
}

func newCounts(agg *aggregate.Aggregator) *counts {
	return &counts{agg: agg, m: map[string]int64{}, sum: map[string]float64{}}
}

func (c *counts) drain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, s := range c.agg.Snapshot() {
		c.m[k] += s.Count
		c.sum[k] += s.Mean * float64(s.Count)
	}
}

func (c *counts) count(key string) int64 {
	c.drain()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key]
}

func (c *counts) total(key string) float64 {
	c.drain()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sum[key]
}

func waitTickers(t *testing.T, clk *clocktest.Clock, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return clk.Tickers() == n }, wait, tick)
}

func TestPollerSamplesEveryTick(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	p := sampler.NewPoller(clk, agg, 10, map[string]sampler.Reader{"a": &reader{}, "b": &reader{}}, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)

	for i := 0; i < 5; i++ {
		clk.Advance(100 * time.Millisecond) // 10 Hz
	}
	require.Eventually(t, func() bool { return cn.count("a") >= 5 && cn.count("b") >= 5 }, wait, tick)
	p.Stop()
	require.Equal(t, int64(5), cn.count("a"))
	require.Equal(t, int64(5), cn.count("b"))
	require.Equal(t, 0, clk.Tickers())
}

func TestPollerIntervalFollowsRate(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	p := sampler.NewPoller(clk, agg, 4, map[string]sampler.Reader{"a": &reader{}}, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)

	clk.Advance(700 * time.Millisecond) // 250ms period: ticks at 250, 500
	require.Eventually(t, func() bool { return cn.count("a") >= 2 }, wait, tick)
	p.Stop()
	require.Equal(t, int64(2), cn.count("a"))
}

func TestPollerReadErrors(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	boom := errors.New("boom")
	var log errLog
	bad := &reader{err: boom}
	p := sampler.NewPoller(clk, agg, 10, map[string]sampler.Reader{"bad": bad, "good": &reader{}}, log.add)
	p.Start(context.Background())
	waitTickers(t, clk, 1)

	clk.Advance(200 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("good") >= 2 && len(log.get("bad")) >= 2 }, wait, tick)
	p.Stop()
	require.Equal(t, int64(0), cn.count("bad"))
	require.Empty(t, log.get("good"))
	for _, err := range log.get("bad") {
		require.ErrorIs(t, err, boom)
	}
}

func TestPollerNilOnErr(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	bad := &reader{err: errors.New("boom")}
	p := sampler.NewPoller(clk, agg, 10, map[string]sampler.Reader{"bad": bad}, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool { return bad.n.Load() >= 1 }, wait, tick)
	p.Stop()
	require.Empty(t, agg.Snapshot())
}

func TestPollerReadsSharedFileOncePerTick(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	var reads atomic.Int64
	vals := []float64{10, 20, 30, 40}
	chans := map[string]sampler.Reader{}
	for i, k := range []string{"w", "x", "y", "z"} {
		chans[k] = &multi{file: "/q", pos: i, reads: &reads, vals: vals}
	}
	single := &reader{}
	chans["temp"] = single
	other := &multi{file: "/other", pos: 1, reads: &reads, vals: []float64{1, 2}}
	chans["o"] = other

	p := sampler.NewPoller(clk, agg, 10, chans, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	clk.Advance(300 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("z") >= 3 && cn.count("temp") >= 3 && cn.count("o") >= 3 }, wait, tick)
	p.Stop()

	// Two distinct files, three ticks each.
	require.Equal(t, int64(6), reads.Load())
	require.Equal(t, int64(0), other.singles.Load())
	require.InDelta(t, 3*10, cn.total("w"), 1e-9)
	require.InDelta(t, 3*20, cn.total("x"), 1e-9)
	require.InDelta(t, 3*30, cn.total("y"), 1e-9)
	require.InDelta(t, 3*40, cn.total("z"), 1e-9)
	require.InDelta(t, 3*2, cn.total("o"), 1e-9)
}

func TestPollerMultiReaderWithoutFileUsesRead(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	var reads atomic.Int64
	m := &multi{noFile: true, reads: &reads}
	p := sampler.NewPoller(clk, agg, 10, map[string]sampler.Reader{"m": m}, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	clk.Advance(200 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("m") >= 2 }, wait, tick)
	p.Stop()
	require.Equal(t, int64(0), reads.Load())
	require.InDelta(t, 84, cn.total("m"), 1e-9)
}

func TestPollerSharedFileReadErrorReportsEverySibling(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	boom := errors.New("torn")
	var reads atomic.Int64
	var log errLog
	chans := map[string]sampler.Reader{}
	for i, k := range []string{"w", "x", "y", "z"} {
		chans[k] = &multi{file: "/q", pos: i, reads: &reads, readErr: boom}
	}
	p := sampler.NewPoller(clk, agg, 10, chans, log.add)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool {
		for k := range chans {
			if len(log.get(k)) < 1 {
				return false
			}
		}
		return true
	}, wait, tick)
	p.Stop()
	require.Equal(t, int64(1), reads.Load())
	for k := range chans {
		require.Len(t, log.get(k), 1)
		require.ErrorIs(t, log.get(k)[0], boom)
		require.Equal(t, int64(0), cn.count(k))
	}
}

func TestPollerPickErrorIsPerKey(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	boom := errors.New("pick")
	var reads atomic.Int64
	var log errLog
	vals := []float64{1, 2}
	chans := map[string]sampler.Reader{
		"ok":  &multi{file: "/q", pos: 0, reads: &reads, vals: vals},
		"bad": &multi{file: "/q", pos: 1, reads: &reads, vals: vals, pickErr: boom},
	}
	p := sampler.NewPoller(clk, agg, 10, chans, log.add)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("ok") >= 1 && len(log.get("bad")) >= 1 }, wait, tick)
	p.Stop()
	require.Equal(t, int64(0), cn.count("bad"))
	require.Empty(t, log.get("ok"))
	require.ErrorIs(t, log.get("bad")[0], boom)
}

func TestPollerStopWaitsAndIsIdempotent(t *testing.T) {
	clk := clocktest.New(epoch)
	p := sampler.NewPoller(clk, aggregate.New(), 10, map[string]sampler.Reader{"a": &reader{}}, nil)
	p.Stop() // before Start: no-op
	p.Start(context.Background())
	p.Start(context.Background()) // second Start is ignored
	waitTickers(t, clk, 1)
	p.Stop()
	require.Equal(t, 0, clk.Tickers()) // goroutine finished and ticker stopped by the time Stop returns
	p.Stop()
}

func TestPollerStopsWhenContextCancelled(t *testing.T) {
	clk := clocktest.New(epoch)
	ctx, cancel := context.WithCancel(context.Background())
	p := sampler.NewPoller(clk, aggregate.New(), 10, map[string]sampler.Reader{"a": &reader{}}, nil)
	p.Start(ctx)
	waitTickers(t, clk, 1)
	cancel()
	waitTickers(t, clk, 0)
	p.Stop()
}

func TestPollerNonPositiveRateDoesNotPoll(t *testing.T) {
	clk := clocktest.New(epoch)
	for _, rate := range []float64{0, -1} {
		p := sampler.NewPoller(clk, aggregate.New(), rate, map[string]sampler.Reader{"a": &reader{}}, nil)
		p.Start(context.Background())
		require.Equal(t, 0, clk.Tickers())
		p.Stop()
	}
}

func TestPollerClampsHugeRate(t *testing.T) {
	clk := clocktest.New(epoch)
	p := sampler.NewPoller(clk, aggregate.New(), 1e12, map[string]sampler.Reader{"a": &reader{}}, nil)
	p.Start(context.Background())
	waitTickers(t, clk, 1)
	p.Stop()
}

func specOf(rate float64, keys ...string) sampler.DeviceSpec {
	chans := map[string]sampler.Reader{}
	for _, k := range keys {
		chans[k] = &reader{}
	}
	return sampler.DeviceSpec{Rate: rate, Chans: chans}
}

func TestManagerSyncAddRemove(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	m := sampler.NewManager(clk, agg, nil)
	defer m.Close()

	m.Sync(map[string]sampler.DeviceSpec{"d1": specOf(10, "a"), "d2": specOf(10, "b")})
	require.Equal(t, 2, clk.Tickers())

	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("a") >= 1 && cn.count("b") >= 1 }, wait, tick)

	// d2 removed: its poller stops, d1 keeps running.
	m.Sync(map[string]sampler.DeviceSpec{"d1": specOf(10, "a")})
	require.Equal(t, 1, clk.Tickers())
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("a") >= 2 }, wait, tick)
	require.Equal(t, int64(1), cn.count("b"))
}

type constReader float64

func (c constReader) Read() (float64, error) { return float64(c), nil }

func TestManagerSyncKeepsPhaseAndRefreshesReaders(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	m := sampler.NewManager(clk, agg, nil)
	defer m.Close()
	spec := func(v float64) map[string]sampler.DeviceSpec {
		return map[string]sampler.DeviceSpec{"d": {Rate: 10, Chans: map[string]sampler.Reader{"a": constReader(v)}}}
	}

	m.Sync(spec(1))
	clk.Advance(50 * time.Millisecond) // half a period, no tick yet
	require.Equal(t, int64(0), cn.count("a"))

	// Same rate and keys: the poller keeps its ticker (a restart would need a
	// full 100ms more) but samples the new readers from now on.
	m.Sync(spec(5))
	require.Equal(t, 1, clk.Tickers())
	clk.Advance(50 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("a") >= 1 }, wait, tick)
	require.InDelta(t, 5, cn.total("a"), 1e-9)
}

func TestManagerSyncSwapsKeySetWithoutRestart(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	m := sampler.NewManager(clk, agg, nil)
	defer m.Close()
	m.Sync(map[string]sampler.DeviceSpec{"d": {Rate: 10, Chans: map[string]sampler.Reader{"a": constReader(1)}}})
	clk.Advance(50 * time.Millisecond)
	m.Sync(map[string]sampler.DeviceSpec{"d": {Rate: 10, Chans: map[string]sampler.Reader{"b": constReader(2)}}})
	clk.Advance(50 * time.Millisecond)
	require.Eventually(t, func() bool { return cn.count("b") >= 1 }, wait, tick)
	require.Equal(t, int64(0), cn.count("a"))
	require.Equal(t, 1, clk.Tickers())
}

func TestManagerSyncAfterCloseIsNoop(t *testing.T) {
	clk := clocktest.New(epoch)
	m := sampler.NewManager(clk, aggregate.New(), nil)
	m.Close()
	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(10, "a")})
	require.Equal(t, 0, clk.Tickers())
}

func TestManagerSyncRestartsOnRateChange(t *testing.T) {
	clk := clocktest.New(epoch)
	agg := aggregate.New()
	cn := newCounts(agg)
	m := sampler.NewManager(clk, agg, nil)
	defer m.Close()

	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(10, "a")})
	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(20, "a")})
	require.Equal(t, 1, clk.Tickers())

	clk.Advance(100 * time.Millisecond) // 50ms period: two ticks
	require.Eventually(t, func() bool { return cn.count("a") >= 2 }, wait, tick)
	require.Equal(t, int64(2), cn.count("a"))
}

func TestManagerZeroRate(t *testing.T) {
	clk := clocktest.New(epoch)
	m := sampler.NewManager(clk, aggregate.New(), nil)
	defer m.Close()

	// A zero-rate device gets no poller.
	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(0, "a")})
	require.Equal(t, 0, clk.Tickers())

	// A running poller whose rate drops to zero is stopped.
	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(10, "a")})
	require.Equal(t, 1, clk.Tickers())
	m.Sync(map[string]sampler.DeviceSpec{"d": specOf(0, "a")})
	require.Equal(t, 0, clk.Tickers())
}

func TestManagerPassesOnErr(t *testing.T) {
	clk := clocktest.New(epoch)
	var log errLog
	m := sampler.NewManager(clk, aggregate.New(), log.add)
	defer m.Close()
	boom := errors.New("boom")
	m.Sync(map[string]sampler.DeviceSpec{"d": {Rate: 10, Chans: map[string]sampler.Reader{"a": &reader{err: boom}}}})
	clk.Advance(100 * time.Millisecond)
	require.Eventually(t, func() bool { return len(log.get("a")) >= 1 }, wait, tick)
}

func TestManagerCloseStopsAllAndIsRepeatable(t *testing.T) {
	clk := clocktest.New(epoch)
	m := sampler.NewManager(clk, aggregate.New(), nil)
	m.Sync(map[string]sampler.DeviceSpec{"d1": specOf(10, "a"), "d2": specOf(5, "b")})
	require.Equal(t, 2, clk.Tickers())
	m.Close()
	require.Equal(t, 0, clk.Tickers())
	m.Close()
}

func TestManagerConcurrentSync(t *testing.T) {
	clk := clocktest.New(epoch)
	m := sampler.NewManager(clk, aggregate.New(), nil)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				m.Sync(map[string]sampler.DeviceSpec{"d": specOf(float64(10+j%2), "a")})
			}
		}()
	}
	wg.Wait()
	m.Close()
	require.Equal(t, 0, clk.Tickers())
}
