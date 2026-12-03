// Package aggregate computes per-interval statistics over streams of samples.
package aggregate

import (
	"math"
	"sync"
)

// Stats summarizes the samples recorded for one key during an interval.
type Stats struct {
	Count           int64
	Min, Max, Mean  float64
	RMS, PeakToPeak float64
}

type acc struct {
	count    int64
	min, max float64
	sum      float64
	sumsq    float64
}

// Aggregator accumulates samples per key and reports per-interval statistics.
// It is safe for concurrent use.
type Aggregator struct {
	mu sync.Mutex
	m  map[string]*acc
}

// New returns an empty Aggregator.
func New() *Aggregator {
	return &Aggregator{m: make(map[string]*acc)}
}

// Add records sample v under key. NaN and +/-Inf values are dropped and are
// not counted anywhere.
func (a *Aggregator) Add(key string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.m[key]
	if !ok {
		a.m[key] = &acc{count: 1, min: v, max: v, sum: v, sumsq: v * v}
		return
	}
	c.count++
	c.min = math.Min(c.min, v)
	c.max = math.Max(c.max, v)
	c.sum += v
	c.sumsq += v * v
}

// Snapshot returns stats for every key with at least one sample since the
// last Snapshot, then resets all keys.
func (a *Aggregator) Snapshot() map[string]Stats {
	a.mu.Lock()
	m := a.m
	a.m = make(map[string]*acc)
	a.mu.Unlock()

	out := make(map[string]Stats, len(m))
	for k, c := range m {
		n := float64(c.count)
		out[k] = Stats{
			Count:      c.count,
			Min:        c.min,
			Max:        c.max,
			Mean:       c.sum / n,
			RMS:        math.Sqrt(c.sumsq / n),
			PeakToPeak: c.max - c.min,
		}
	}
	return out
}
