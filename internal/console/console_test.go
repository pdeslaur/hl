package console

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chainguard-dev/clog"
)

// lines logs with a handler and returns its lines, the time cut off.
func lines(t *testing.T, color bool, f func(*slog.Logger)) []string {
	t.Helper()
	var out bytes.Buffer
	f(slog.New(New(&out, slog.LevelInfo, color)))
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

func TestColorsByLevel(t *testing.T) {
	got := lines(t, true, func(log *slog.Logger) {
		log.Info("plain")
		log.Warn("touch your security key")
		log.Error("failed", "error", "boom")
	})
	if len(got) != 3 {
		t.Fatalf("got %d lines, want 3", len(got))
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

// output is a terminal the animation can draw on while a test reads it.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

// take returns what was written since the last take.
func (o *output) take() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	defer o.buf.Reset()
	return o.buf.String()
}

const touch = "🔑 Touch your security key"

// touchLine is how a host's waiting line ends on a terminal, before the
// animation's first step.
func touchLine(host, more string) string {
	return host + "  " + bold + yellow + touch + " " + spinner[0] + more + reset
}

func TestWaitOnATerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out output
		log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true))).With("host", "node02")
		done := Wait(log, touch)
		if got := out.take(); !strings.HasSuffix(got, touchLine("node02", "")) {
			t.Errorf("output %q doesn't show the wait", got)
		}

		// Cleared for a line above, drawn again below it.
		log.Info("installing agent")
		got := out.take()
		if !strings.HasPrefix(got, clearLine+dim) {
			t.Errorf("output %q doesn't clear the waiting line", got)
		}
		_, below, _ := strings.Cut(got, "installing agent\n")
		if !strings.HasSuffix(below, touchLine("node02", "")) {
			t.Errorf("output %q doesn't show the wait below what's logged", got)
		}

		// Replaced by done's line, and nothing drawn after.
		done("✅ Security key touched", nil)
		got = out.take()
		if !strings.HasPrefix(got, clearLine+dim) || !strings.HasSuffix(got, "node02  ✅ Security key touched\n") {
			t.Errorf("output %q doesn't replace the wait with done's line", got)
		}
		time.Sleep(tick) // The animation stops at its next step.
	})
}

// Of several waits, the oldest shows, with how many more there are, and each
// done ends its own.
func TestWaitsOnATerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out output
		log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true)))
		done1 := Wait(log.With("host", "node01"), touch)
		done2 := Wait(log.With("host", "node02"), touch)
		done3 := Wait(log.With("host", "node03"), touch)
		if got := out.take(); !strings.HasSuffix(got, touchLine("node01", " (and 2 more)")) {
			t.Errorf("output %q doesn't end with node01's wait and 2 more", got)
		}

		for _, step := range []struct {
			host string
			done func(string, error)
			want string
		}{
			{"node02", done2, touchLine("node01", " (and 1 more)")},
			{"node01", done1, touchLine("node03", "")},
		} {
			step.done("✅ Security key touched", nil)
			got := out.take()
			_, below, _ := strings.Cut(got, step.host+"  ✅ Security key touched\n")
			if !strings.HasSuffix(below, step.want) || strings.Contains(below, "\n") {
				t.Errorf("%s done: output %q doesn't show only %q below done's line", step.host, got, step.want)
			}
		}

		// A failed wait's line and error are red.
		done3("❌ Security key didn't sign", errors.New("timeout"))
		want := "node03  " + red + "❌ Security key didn't sign" + reset + " " + dim + "error=" + reset + red + "timeout" + reset + "\n"
		if got := out.take(); !strings.HasSuffix(got, want) {
			t.Errorf("output %q doesn't end with %q", got, want)
		}
		time.Sleep(tick) // The animation stops at its next step.
	})
}

// Uploads stay above the waiting line, even those that start after it.
func TestWaitBelowUploads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out output
		log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true)))
		doneWait := Wait(log.With("host", "node02"), touch)
		_, doneUpload := Upload(log.With("host", "node01"), "uploading agent", strings.NewReader(""), 2e6)
		const uploadLine = "node01  uploading agent   0% 0.0/2.0 MB"
		out.take()

		// Both lines are cleared, then drawn again below the one logged.
		log.Info("something else")
		got := out.take()
		if !strings.HasPrefix(got, clearLine+clearUp+dim) {
			t.Errorf("output %q doesn't clear both lines", got)
		}
		_, below, _ := strings.Cut(got, "something else\n")
		first, second, _ := strings.Cut(below, "\n")
		if !strings.HasSuffix(first, uploadLine) || !strings.HasSuffix(second, touchLine("node02", "")) {
			t.Errorf("output %q doesn't show the upload, then the wait, below what's logged", got)
		}

		doneWait("✅ Security key touched", nil)
		got = out.take()
		if !strings.HasPrefix(got, clearLine+clearUp+dim) {
			t.Errorf("output %q doesn't clear both lines", got)
		}
		_, below, _ = strings.Cut(got, "node02  ✅ Security key touched\n")
		if !strings.HasSuffix(below, uploadLine) || strings.Contains(below, "\n") {
			t.Errorf("output %q doesn't show only the upload below done's line", got)
		}

		doneUpload()
		time.Sleep(tick) // The animation stops at its next step.
	})
}

func TestWaitElsewhere(t *testing.T) {
	got := lines(t, false, func(l *slog.Logger) {
		log := clog.NewLogger(l).With("host", "node02")
		done := Wait(log, touch)
		done("❌ Security key didn't sign", errors.New("timeout"))
		done = Wait(log, touch)
		done("✅ Security key touched", nil)
	})
	want := []string{
		"node02  " + touch,
		"node02  ❌ Security key didn't sign error=timeout",
		"node02  " + touch,
		"node02  ✅ Security key touched",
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
