package console

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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

// terminal keeps what's written to it. The animation writes while a test reads,
// so it has a lock.
type terminal struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func (t *terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.out.Write(p)
}

// take returns what was written since the last take.
func (t *terminal) take() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer t.out.Reset()
	return t.out.String()
}

// advance moves a synctest bubble's clock by d, and returns once the animation
// has drawn what was due by then. A test ends with an advance by a tick after
// its last line is done: the animation stops at its next tick, and synctest
// fails a test that leaves it running.
func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

const touch = "🔑 Touch your security key"

// touchLine is how a host's waiting line ends on a terminal, before the
// animation's first step.
func touchLine(host, more string) string {
	return host + "  " + bold + yellow + touch + " " + spinner[0] + more + reset
}

func TestWaitOnATerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true))).With("host", "node02")
		done := Wait(log, touch)
		log.Info("installing agent")

		got := term.take()
		waiting := "node02  " + bold + yellow + touch + " "
		for _, want := range []string{
			// Drawn, then cleared for a line above, drawn again below it.
			waiting + spinner[0],
			clearLine + dim,
			"installing agent\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("output %q doesn't contain %q", got, want)
			}
		}
		if !strings.HasSuffix(got, waiting+spinner[0]+reset) {
			t.Errorf("output %q doesn't end with the waiting line", got)
		}

		// The spinner advances every tick, in place.
		for _, frame := range spinner[1:3] {
			advance(tick)
			got := term.take()
			if !strings.HasPrefix(got, clearLine) || !strings.HasSuffix(got, waiting+frame+reset) {
				t.Errorf("after a tick, output %q doesn't redraw the line with %q", got, frame)
			}
		}

		// Replaced by done's line, and nothing drawn after.
		done("✅ Security key touched", nil)
		got = term.take()
		if !strings.HasPrefix(got, clearLine) || !strings.HasSuffix(got, "✅ Security key touched\n") {
			t.Errorf("output %q doesn't replace the waiting line with done's", got)
		}
		advance(tick)
		if got := term.take(); got != "" {
			t.Errorf("drew %q after done's line", got)
		}
	})
}

// The animation stops once nothing is live, and starts again for the next line.
func TestAnimationRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true)))
		Wait(log, "first")("done", nil)
		advance(tick)
		term.take()

		done := Wait(log, "second")
		drawn := term.take()
		advance(tick)
		if got := term.take(); !strings.Contains(got, "second") || got == clearLine+drawn {
			t.Errorf("after a tick, output %q doesn't advance the spinner of %q", got, drawn)
		}
		done("done", nil)
		advance(tick)
	})
}

// Of several waits, the oldest shows, with how many more there are, and each
// done ends its own.
func TestWaitsOnATerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true)))
		done1 := Wait(log.With("host", "node01"), touch)
		done2 := Wait(log.With("host", "node02"), touch)
		done3 := Wait(log.With("host", "node03"), touch)
		if got := term.take(); !strings.HasSuffix(got, touchLine("node01", " (and 2 more)")) {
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
			got := term.take()
			_, below, _ := strings.Cut(got, step.host+"  ✅ Security key touched\n")
			if !strings.HasSuffix(below, step.want) || strings.Contains(below, "\n") {
				t.Errorf("%s done: output %q doesn't show only %q below done's line", step.host, got, step.want)
			}
		}

		// A failed wait's line and error are red.
		done3("❌ Security key didn't sign", errors.New("timeout"))
		want := "node03  " + red + "❌ Security key didn't sign" + reset + " " + dim + "error=" + reset + red + "timeout" + reset + "\n"
		if got := term.take(); !strings.HasSuffix(got, want) {
			t.Errorf("output %q doesn't end with %q", got, want)
		}
		advance(tick)
	})
}

// Uploads stay above the waiting line, even those that start after it.
func TestWaitBelowUploads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true)))
		doneWait := Wait(log.With("host", "node02"), touch)
		_, doneUpload := Upload(log.With("host", "node01"), "uploading agent", strings.NewReader(""), 2e6)
		const uploadLine = "node01  uploading agent   0% 0.0/2.0 MB"
		term.take()

		// Both lines are cleared, then drawn again below the one logged.
		log.Info("something else")
		got := term.take()
		if !strings.HasPrefix(got, clearLine+clearUp+dim) {
			t.Errorf("output %q doesn't clear both lines", got)
		}
		_, below, _ := strings.Cut(got, "something else\n")
		first, second, _ := strings.Cut(below, "\n")
		if !strings.HasSuffix(first, uploadLine) || !strings.HasSuffix(second, touchLine("node02", "")) {
			t.Errorf("output %q doesn't show the upload, then the wait, below what's logged", got)
		}

		doneWait("✅ Security key touched", nil)
		got = term.take()
		if !strings.HasPrefix(got, clearLine+clearUp+dim) {
			t.Errorf("output %q doesn't clear both lines", got)
		}
		_, below, _ = strings.Cut(got, "node02  ✅ Security key touched\n")
		if !strings.HasSuffix(below, uploadLine) || strings.Contains(below, "\n") {
			t.Errorf("output %q doesn't show only the upload below done's line", got)
		}

		doneUpload()
		advance(tick)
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
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true)))
		a, doneA := Upload(log.With("host", "node01"), "uploading agent", bytes.NewReader(make([]byte, 2e6)), 2e6)
		_, doneB := Upload(log.With("host", "node02"), "uploading agent", strings.NewReader(""), 5e6)
		defer func() {
			doneA()
			doneB()
			advance(tick)
		}()
		if _, err := io.ReadFull(a, make([]byte, 5e5)); err != nil {
			t.Fatal(err)
		}
		term.take()

		// Both lines are cleared, then drawn again with the progress: by
		// themselves at the next tick, and below a line logged.
		check := func(got, below string) {
			t.Helper()
			if !strings.HasPrefix(got, clearLine+clearUp) {
				t.Errorf("output %q doesn't clear both lines", got)
			}
			for _, want := range []string{"node01  uploading agent  25% 0.5/2.0 MB\n", "node02  uploading agent   0% 0.0/5.0 MB"} {
				if !strings.Contains(below, want) {
					t.Errorf("output %q doesn't show %q", got, want)
				}
			}
		}
		advance(tick)
		got := term.take()
		check(got, got)
		log.Info("something else")
		got = term.take()
		_, below, _ := strings.Cut(got, "something else\n")
		check(got, below)

		doneA()
		doneB()
		if got := term.take(); !strings.HasSuffix(got, clearLine) {
			t.Errorf("output %q doesn't end by clearing the last line", got)
		}
		log.Info("all uploaded")
		if got := term.take(); strings.Contains(got, clearLine) || strings.Contains(got, clearUp) || !strings.HasSuffix(got, "all uploaded\n") {
			t.Errorf("output %q isn't only the line logged", got)
		}
		advance(tick)
		if got := term.take(); got != "" {
			t.Errorf("drew %q with no upload left", got)
		}
	})
}

// The speed is the recent one, so a stalled upload shows none.
func TestUploadSpeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term terminal
		log := clog.NewLogger(slog.New(New(&term, slog.LevelInfo, true)))
		r, done := Upload(log, "uploading agent", bytes.NewReader(make([]byte, 5e6)), 5e6)
		defer func() {
			done()
			advance(tick)
		}()
		start := time.Now()
		// Each step reads, then looks at the line at a time since the start.
		// The speed is sampled every 3 seconds.
		for _, step := range []struct {
			read int
			at   time.Duration
			want string
		}{
			{1e5, time.Second, "  2% 0.1/5.0 MB"},
			{1e5, 2 * time.Second, "  4% 0.2/5.0 MB"},
			{1e5, 3 * time.Second, "  6% 0.3/5.0 MB 100 kB/s"},
			{0, 5 * time.Second, "  6% 0.3/5.0 MB 100 kB/s"},
			{0, 6 * time.Second, "  6% 0.3/5.0 MB 0 kB/s"},
			{47e5, 7 * time.Second, "100% 5.0/5.0 MB, waiting for the host"},
		} {
			if _, err := io.ReadFull(r, make([]byte, step.read)); err != nil {
				t.Fatal(err)
			}
			advance(step.at - time.Since(start))
			if got := term.take(); !strings.HasSuffix(got, "uploading agent "+step.want) {
				t.Errorf("after %s: %q, want it to end with %q", step.at, got, step.want)
			}
		}
	})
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

// Prompts ask IsTerminal, so NO_COLOR must not change its answer.
func TestTerminalAndColor(t *testing.T) {
	// A character device, which passes for a terminal.
	device, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	for _, tc := range []struct {
		name            string
		f               *os.File
		noColor         string
		terminal, color bool
	}{
		{"terminal", device, "", true, true},
		{"terminal with NO_COLOR", device, "1", true, false},
		{"file", file, "", false, false},
		{"file with NO_COLOR", file, "1", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			if got := IsTerminal(tc.f); got != tc.terminal {
				t.Errorf("IsTerminal = %v, want %v", got, tc.terminal)
			}
			if got := UseColor(tc.f); got != tc.color {
				t.Errorf("UseColor = %v, want %v", got, tc.color)
			}
		})
	}
}
