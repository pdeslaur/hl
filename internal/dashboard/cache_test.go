package dashboard

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/wire"
)

type countingReporter struct {
	calls atomic.Int32
}

func (r *countingReporter) Report(_ context.Context, host string) Report {
	r.calls.Add(1)
	return Report{Snapshot: &wire.Snapshot{Taken: t0}}
}

func TestCacheServesFromMemoryAfterRefresh(t *testing.T) {
	up := &countingReporter{}
	c := NewCache(up, []string{"pi01", "pi02"}, time.Hour)

	c.Refresh(t.Context())
	if got := up.calls.Load(); got != 2 {
		t.Fatalf("after Refresh: calls = %d, want 2", got)
	}

	// Subsequent Report calls serve straight from cache without hitting upstream.
	for range 5 {
		rep := c.Report(t.Context(), "pi01")
		if rep.Snapshot == nil || !rep.Snapshot.Taken.Equal(t0) {
			t.Fatalf("cached report = %+v, want snapshot at %v", rep, t0)
		}
	}
	if got := up.calls.Load(); got != 2 {
		t.Fatalf("after cached reads: calls = %d, want 2", got)
	}
}

func TestCacheColdStartFallback(t *testing.T) {
	up := &countingReporter{}
	c := NewCache(up, []string{"pi01"}, time.Hour)

	rep := c.Report(t.Context(), "pi01")
	if rep.Snapshot == nil {
		t.Fatal("cold-start Report returned nil snapshot")
	}
	// Second read hits cache.
	_ = c.Report(t.Context(), "pi01")
	if got := up.calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}
