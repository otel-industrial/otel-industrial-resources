package clocktest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
)

var (
	_ sampler.Clock  = (*Clock)(nil)
	_ sampler.Ticker = (*ticker)(nil)
)

var epoch = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func recv(t *testing.T, ch <-chan time.Time) time.Time {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for tick")
		return time.Time{}
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for Advance to return")
	}
}

func advanceAsync(c *Clock, d time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Advance(d)
	}()
	return done
}

func TestNowAdvances(t *testing.T) {
	c := New(epoch)
	require.Equal(t, epoch, c.Now())
	c.Advance(90 * time.Second)
	require.Equal(t, epoch.Add(90*time.Second), c.Now())
}

func TestTickerFiresOncePerPeriod(t *testing.T) {
	c := New(epoch)
	tk := c.NewTicker(100 * time.Millisecond)
	require.Equal(t, 1, c.Tickers())

	done := advanceAsync(c, 250*time.Millisecond)
	require.Equal(t, epoch.Add(100*time.Millisecond), recv(t, tk.C()))
	require.Equal(t, epoch.Add(200*time.Millisecond), recv(t, tk.C()))
	waitDone(t, done)

	// 50ms of the third period has elapsed, 50ms more completes it.
	done = advanceAsync(c, 50*time.Millisecond)
	require.Equal(t, epoch.Add(300*time.Millisecond), recv(t, tk.C()))
	waitDone(t, done)
}

func TestTickerStartsAtCreationTime(t *testing.T) {
	c := New(epoch)
	c.Advance(time.Hour)
	tk := c.NewTicker(time.Second)
	done := advanceAsync(c, time.Second)
	require.Equal(t, epoch.Add(time.Hour+time.Second), recv(t, tk.C()))
	waitDone(t, done)
}

func TestNoTickBeforePeriod(t *testing.T) {
	c := New(epoch)
	tk := c.NewTicker(time.Second)
	c.Advance(999 * time.Millisecond) // would block if a tick were due
	select {
	case <-tk.C():
		require.FailNow(t, "unexpected tick")
	default:
	}
}

func TestStopRemovesTickerAndReleasesAdvance(t *testing.T) {
	c := New(epoch)
	a := c.NewTicker(time.Second)
	b := c.NewTicker(time.Second)
	require.Equal(t, 2, c.Tickers())

	// Advance blocks delivering to a, which nobody reads. Stop releases it.
	done := advanceAsync(c, time.Second)
	require.Never(t, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}, 50*time.Millisecond, 10*time.Millisecond)
	a.Stop()
	a.Stop() // idempotent
	require.Equal(t, 1, c.Tickers())
	recv(t, b.C())
	waitDone(t, done)

	b.Stop()
	require.Equal(t, 0, c.Tickers())
	c.Advance(time.Hour) // no tickers, nothing to deliver
}

func TestTwoPeriods(t *testing.T) {
	c := New(epoch)
	fast := c.NewTicker(time.Second)
	slow := c.NewTicker(3 * time.Second)
	done := advanceAsync(c, 3*time.Second)
	for i := 1; i <= 3; i++ {
		require.Equal(t, epoch.Add(time.Duration(i)*time.Second), recv(t, fast.C()))
	}
	require.Equal(t, epoch.Add(3*time.Second), recv(t, slow.C()))
	waitDone(t, done)
}
