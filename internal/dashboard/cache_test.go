package dashboard

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

// sequenceReporter answers each call with the next of its reports.
type sequenceReporter struct {
	reports []Report
	calls   atomic.Int32
}

func (r *sequenceReporter) Report(context.Context, string) Report {
	return r.reports[r.calls.Add(1)-1]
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

func TestCacheRefreshReplacesReport(t *testing.T) {
	first := Report{Snapshot: &wire.Snapshot{Taken: t0}}
	for _, tc := range []struct {
		name   string
		second Report
	}{
		{"newer report", Report{Snapshot: &wire.Snapshot{Taken: t0.Add(time.Minute)}}},
		{"failed report", Report{Err: errors.New("connection refused")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewCache(&sequenceReporter{reports: []Report{first, tc.second}}, []string{"pi01"}, time.Hour)
			for i, want := range []Report{first, tc.second} {
				c.Refresh(t.Context())
				if got := c.Report(t.Context(), "pi01"); got != want {
					t.Fatalf("after refresh %d: report = %+v, want %+v", i+1, got, want)
				}
			}
		})
	}
}

func TestCacheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		up := &countingReporter{}
		c := NewCache(up, []string{"pi01"}, time.Minute)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.Run(ctx)
		}()

		synctest.Wait()
		if got := up.calls.Load(); got != 1 {
			t.Fatalf("at start: calls = %d, want 1", got)
		}
		for i := range int32(2) {
			time.Sleep(c.Interval)
			synctest.Wait()
			if got, want := up.calls.Load(), i+2; got != want {
				t.Fatalf("after %d intervals: calls = %d, want %d", i+1, got, want)
			}
		}

		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("Run didn't return after its context was canceled")
		}
	})
}
