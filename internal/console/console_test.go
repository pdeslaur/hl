package console

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
)

// lines logs with a handler at the debug level and returns its lines, the time
// cut off.
func lines(t *testing.T, color bool, f func(*slog.Logger)) []string {
	t.Helper()
	var out bytes.Buffer
	f(slog.New(New(&out, slog.LevelDebug, color)))
	var got []string
	for line := range strings.Lines(out.String()) {
		line = strings.TrimSuffix(line, "\n")
		if !color {
			if _, err := time.Parse("15:04:05", line[:8]); err != nil {
				t.Fatalf("line %q doesn't start with the time", line)
			}
			line = line[9:]
		}
		got = append(got, line)
	}
	return got
}

func TestHostPrefixAligns(t *testing.T) {
	got := lines(t, false, func(log *slog.Logger) {
		log.Info("opening a bastion session", "session", "ocid1.x")
		log.With("host", "node02").Info("no changes")
		log.Info("installing agent", "host", "nas01", "bytes", 5439648)
		log.With("host", "jellyfin-sso").Info("no changes")
	})
	want := []string{
		"        opening a bastion session session=ocid1.x",
		"node02  no changes",
		"nas01   installing agent bytes=5439648",
		"jellyfin-sso  no changes",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestQuotesAndGroups(t *testing.T) {
	got := lines(t, false, func(log *slog.Logger) {
		log.WithGroup("unit").Info("failed", "name", "a b", "error", "")
	})
	want := `        failed unit.name="a b" unit.error=""`
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// In a group, host is an attribute like any other, not the line's host.
func TestHostInAGroup(t *testing.T) {
	got := lines(t, false, func(log *slog.Logger) {
		unit := log.With("host", "node02").WithGroup("unit")
		unit.With("host", "x").Info("attached")
		unit.Info("passed", "host", "x")
	})
	want := []string{
		"node02  attached unit.host=x",
		"node02  passed unit.host=x",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestNestedAndUnnamedGroups(t *testing.T) {
	got := lines(t, false, func(log *slog.Logger) {
		log.WithGroup("a").WithGroup("b").Info("nested", "k", 1)
		// Logger.WithGroup doesn't pass an empty name on to the handler.
		h := log.Handler()
		slog.New(h.WithGroup("")).Info("unnamed", "host", "node02", "k", 1)
		slog.New(h.WithGroup("a").WithGroup("")).Info("unnamed in a group", "k", 1)
	})
	want := []string{
		"        nested a.b.k=1",
		"node02  unnamed k=1",
		"        unnamed in a group a.k=1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Loggers made from the same one keep their attributes apart. The three they
// share leave room for a fourth in the slice, which they'd both write to if
// they shared it too.
func TestSiblingsKeepAttrsApart(t *testing.T) {
	got := lines(t, false, func(log *slog.Logger) {
		base := log.With("a", 1, "b", 2, "c", 3)
		d, e := base.With("d", 4), base.With("e", 5)
		d.Info("first")
		d.Info("second")
		e.Info("sibling")
		base.Info("base")
	})
	want := []string{
		"        first a=1 b=2 c=3 d=4",
		"        second a=1 b=2 c=3 d=4",
		"        sibling a=1 b=2 c=3 e=5",
		"        base a=1 b=2 c=3",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Lines logged at once through one logger keep their attributes apart. The
// race detector reports it when they share a slice, even if the lines come out
// right.
func TestConcurrentLinesKeepAttrsApart(t *testing.T) {
	const n = 50
	got := lines(t, false, func(log *slog.Logger) {
		base := log.With("a", 1, "b", 2, "c", 3)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { base.Info("line", "i", i) })
		}
		wg.Wait()
	})
	var want []string
	for i := range n {
		want = append(want, fmt.Sprintf("        line a=1 b=2 c=3 i=%d", i))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestColorsByLevel(t *testing.T) {
	got := lines(t, true, func(log *slog.Logger) {
		log.Info("plain")
		log.Warn("touch your security key")
		log.Error("failed", "error", "boom")
		log.Debug("dialing")
	})
	if len(got) != 4 {
		t.Fatalf("got %d lines, want 4", len(got))
	}
	if !strings.Contains(got[0], "  plain") {
		t.Errorf("info %q isn't plain", got[0])
	}
	if !strings.Contains(got[1], bold+yellow+"touch your security key"+reset) {
		t.Errorf("warning %q isn't bold yellow", got[1])
	}
	if !strings.Contains(got[2], red+"failed"+reset) || !strings.Contains(got[2], red+"boom"+reset) {
		t.Errorf("error %q isn't red", got[2])
	}
	if !strings.Contains(got[3], dim+"dialing"+reset) {
		t.Errorf("debug %q isn't dim", got[3])
	}
}

func TestLevel(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(&out, slog.LevelInfo, false))
	log.Debug("hidden")
	if !New(&out, slog.LevelDebug, false).Enabled(context.Background(), slog.LevelDebug) {
		t.Error("debug isn't enabled at the debug level")
	}
	if out.Len() != 0 {
		t.Errorf("logged %q below the level", out.String())
	}
}

func TestWaitOnATerminal(t *testing.T) {
	var out bytes.Buffer
	log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true))).With("host", "node02")
	done := Wait(log, "🔑 Touch your security key")
	log.Info("installing agent")
	done("✅ Security key touched", nil)

	got := out.String()
	for _, want := range []string{
		// Drawn, then cleared for a line above, drawn again below it.
		"node02  " + bold + yellow + "🔑 Touch your security key " + spinner[0],
		clearLine + dim,
		"installing agent\n",
		// Replaced by done's line, and nothing drawn after.
		"✅ Security key touched\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output %q doesn't contain %q", got, want)
		}
	}
	if !strings.HasSuffix(got, "✅ Security key touched\n") {
		t.Errorf("output %q goes on after done's line", got)
	}
}

func TestWaitElsewhere(t *testing.T) {
	got := lines(t, false, func(l *slog.Logger) {
		log := clog.NewLogger(l).With("host", "node02")
		done := Wait(log, "🔑 Touch your security key")
		done("❌ Security key didn't sign", errors.New("timeout"))
	})
	want := []string{
		"node02  🔑 Touch your security key",
		"node02  ❌ Security key didn't sign error=timeout",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Each upload has a line of its own, below what's logged, gone once done.
func TestUploadsOnATerminal(t *testing.T) {
	var out bytes.Buffer
	log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true)))
	s := log.Handler().(*Handler).shared
	a, doneA := Upload(log.With("host", "node01"), "uploading agent", bytes.NewReader(make([]byte, 2e6)), 2e6)
	_, doneB := Upload(log.With("host", "node02"), "uploading agent", strings.NewReader(""), 5e6)
	if _, err := io.ReadFull(a, make([]byte, 5e5)); err != nil {
		t.Fatal(err)
	}

	s.mu.Lock()
	out.Reset()
	s.mu.Unlock()
	log.Info("something else")
	s.mu.Lock()
	got := out.String()
	s.mu.Unlock()
	// Both lines are cleared, then drawn again below the one logged.
	if !strings.Contains(got, clearLine+clearUp) {
		t.Errorf("output %q doesn't clear both lines", got)
	}
	_, below, _ := strings.Cut(got, "something else\n")
	for _, want := range []string{"node01  uploading agent  25% 0.5/2.0 MB\n", "node02  uploading agent   0% 0.0/5.0 MB"} {
		if !strings.Contains(below, want) {
			t.Errorf("output %q doesn't show %q below what's logged", got, want)
		}
	}

	doneA()
	doneB()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drawn != 0 || !strings.HasSuffix(out.String(), clearLine) {
		t.Errorf("%d lines still drawn: %q", s.drawn, out.String())
	}
}

// The speed is the recent one, so a stalled upload shows none.
func TestUploadSpeed(t *testing.T) {
	h := New(io.Discard, slog.LevelInfo, true)
	start := time.Now()
	u := &upload{msg: "uploading agent", start: start, sampled: start, total: 5e6}
	for _, step := range []struct {
		at   time.Duration
		sent int64
		want string
	}{
		{time.Second, 1e5, "  2% 0.1/5.0 MB"},
		{4 * time.Second, 4e5, "  8% 0.4/5.0 MB 100 kB/s"},
		{8 * time.Second, 4e5, "  8% 0.4/5.0 MB 0 kB/s"},
		{12 * time.Second, 5e6, "100% 5.0/5.0 MB, waiting for the host"},
	} {
		u.sent = step.sent
		if got := h.uploadLine(u, start.Add(step.at)); !strings.HasSuffix(got, "uploading agent "+step.want) {
			t.Errorf("after %s: %q, want it to end with %q", step.at, got, step.want)
		}
	}
}

// Off a terminal, uploads show nothing.
func TestUploadElsewhere(t *testing.T) {
	got := lines(t, false, func(l *slog.Logger) {
		r, done := Upload(clog.NewLogger(l), "uploading agent", strings.NewReader("abc"), 3)
		if b, err := io.ReadAll(r); err != nil || string(b) != "abc" {
			t.Errorf("read %q, %v", b, err)
		}
		done()
	})
	if len(got) != 0 {
		t.Errorf("got %q, want nothing", got)
	}
}
