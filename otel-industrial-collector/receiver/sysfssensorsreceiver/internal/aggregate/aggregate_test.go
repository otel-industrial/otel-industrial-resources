package aggregate

import (
	"math"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSnapshotSequence(t *testing.T) {
	a := New()
	for _, v := range []float64{1, 2, 3, 4} {
		a.Add("k", v)
	}
	s := a.Snapshot()["k"]
	require.Equal(t, int64(4), s.Count)
	require.InDelta(t, 1, s.Min, 1e-12)
	require.InDelta(t, 4, s.Max, 1e-12)
	require.InDelta(t, 2.5, s.Mean, 1e-12)
	require.InDelta(t, math.Sqrt(7.5), s.RMS, 1e-12)
	require.InDelta(t, 3, s.PeakToPeak, 1e-12)
}

func TestSingleSample(t *testing.T) {
	a := New()
	a.Add("k", 5)
	s := a.Snapshot()["k"]
	require.Equal(t, int64(1), s.Count)
	require.InDelta(t, 5, s.Min, 1e-12)
	require.InDelta(t, 5, s.Max, 1e-12)
	require.InDelta(t, 5, s.Mean, 1e-12)
	require.InDelta(t, 5, s.RMS, 1e-12)
	require.InDelta(t, 0, s.PeakToPeak, 1e-12)
}

func TestNegativeValues(t *testing.T) {
	a := New()
	for _, v := range []float64{-3, -1, 2} {
		a.Add("k", v)
	}
	s := a.Snapshot()["k"]
	require.Equal(t, int64(3), s.Count)
	require.InDelta(t, -3, s.Min, 1e-12)
	require.InDelta(t, 2, s.Max, 1e-12)
	require.InDelta(t, -2.0/3.0, s.Mean, 1e-12)
	require.InDelta(t, math.Sqrt(14.0/3.0), s.RMS, 1e-12)
	require.InDelta(t, 5, s.PeakToPeak, 1e-12)
}

func TestNonFiniteDropped(t *testing.T) {
	a := New()
	a.Add("k", 1)
	a.Add("k", math.NaN())
	a.Add("k", math.Inf(1))
	a.Add("k", math.Inf(-1))
	a.Add("k", 3)
	a.Add("only-bad", math.NaN())
	snap := a.Snapshot()
	require.NotContains(t, snap, "only-bad")
	s := snap["k"]
	require.Equal(t, int64(2), s.Count)
	require.InDelta(t, 2, s.Mean, 1e-12)
	require.InDelta(t, 1, s.Min, 1e-12)
	require.InDelta(t, 3, s.Max, 1e-12)
}

func TestSnapshotResets(t *testing.T) {
	a := New()
	a.Add("k", 10)
	require.Len(t, a.Snapshot(), 1)
	require.Empty(t, a.Snapshot())
	a.Add("k", 2)
	s := a.Snapshot()["k"]
	require.Equal(t, int64(1), s.Count)
	require.InDelta(t, 2, s.Min, 1e-12)
	require.InDelta(t, 2, s.Max, 1e-12)
}

func TestKeysIndependentAndEmptyAbsent(t *testing.T) {
	a := New()
	require.Empty(t, a.Snapshot())
	a.Add("a", 1)
	a.Add("b", 9)
	snap := a.Snapshot()
	require.Len(t, snap, 2)
	require.InDelta(t, 1, snap["a"].Mean, 1e-12)
	require.InDelta(t, 9, snap["b"].Mean, 1e-12)
	require.NotContains(t, snap, "c")
}

func TestConcurrentAdds(t *testing.T) {
	a := New()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				a.Add("k", 1)
			}
		}()
	}
	wg.Wait()
	s := a.Snapshot()["k"]
	require.Equal(t, int64(8000), s.Count)
	require.InDelta(t, 1, s.Mean, 1e-12)
}
