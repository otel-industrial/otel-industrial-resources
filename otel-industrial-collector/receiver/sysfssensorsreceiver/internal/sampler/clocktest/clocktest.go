// Package clocktest provides a fake sampler.Clock whose time only moves when a
// test calls Advance.
//
// Advance delivers each due tick in time order and blocks until the receiver
// takes it (or the ticker is stopped), so a test that advances by N periods
// gets exactly N ticks, with no sleeping and no dropped ticks. Tickers reports
// how many tickers are live, so a test can wait for a goroutine to create its
// ticker before it advances.
package clocktest

import (
	"sync"
	"time"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
)

// Clock is a fake clock. It is safe for concurrent use.
type Clock struct {
	mu      sync.Mutex
	now     time.Time
	seq     int
	tickers map[*ticker]struct{}
}

// New returns a Clock that starts at start.
func New(start time.Time) *Clock {
	return &Clock{now: start, tickers: make(map[*ticker]struct{})}
}

// Now returns the fake time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// NewTicker returns a ticker whose first tick is d after the current fake time.
func (c *Clock) NewTicker(d time.Duration) sampler.Ticker {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	t := &ticker{clock: c, d: d, seq: c.seq, next: c.now.Add(d), c: make(chan time.Time), stop: make(chan struct{})}
	c.tickers[t] = struct{}{}
	return t
}

// Tickers returns the number of live (not stopped) tickers.
func (c *Clock) Tickers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tickers)
}

// Advance moves the clock forward by d, delivering every tick that falls due
// along the way in time order (ties in ticker creation order). Callers must
// not call Advance concurrently.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	for {
		var due *ticker
		for t := range c.tickers {
			if t.next.After(target) {
				continue
			}
			if due == nil || t.next.Before(due.next) || (t.next.Equal(due.next) && t.seq < due.seq) {
				due = t
			}
		}
		if due == nil {
			break
		}
		at := due.next
		due.next = at.Add(due.d)
		c.now = at
		c.mu.Unlock()
		select {
		case due.c <- at:
		case <-due.stop:
		}
		c.mu.Lock()
	}
	c.now = target
	c.mu.Unlock()
}

type ticker struct {
	clock *Clock
	d     time.Duration
	seq   int
	next  time.Time // guarded by clock.mu
	c     chan time.Time
	stop  chan struct{}
	once  sync.Once
}

func (t *ticker) C() <-chan time.Time { return t.c }

func (t *ticker) Stop() {
	t.once.Do(func() {
		close(t.stop)
		t.clock.mu.Lock()
		delete(t.clock.tickers, t)
		t.clock.mu.Unlock()
	})
}
