package console

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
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
		log.With("host", "rasp02").Info("no changes")
		log.Info("installing agent", "host", "kvm01", "bytes", 5439648)
		log.With("host", "jellyfin-sso").Info("no changes")
	})
	want := []string{
		"        opening a bastion session session=ocid1.x",
		"rasp02  no changes",
		"kvm01   installing agent bytes=5439648",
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

func TestWaitOnATerminal(t *testing.T) {
	var out bytes.Buffer
	log := clog.NewLogger(slog.New(New(&out, slog.LevelInfo, true))).With("host", "rasp02")
	done := Wait(log, "🔑 Touch your security key")
	log.Info("installing agent")
	done("✅ Security key touched", nil)

	got := out.String()
	for _, want := range []string{
		// Drawn, then cleared for a line above, drawn again below it.
		"rasp02  " + bold + yellow + "🔑 Touch your security key " + spinner[0],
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
		log := clog.NewLogger(l).With("host", "rasp02")
		done := Wait(log, "🔑 Touch your security key")
		done("❌ Security key didn't sign", errors.New("timeout"))
	})
	want := []string{
		"rasp02  🔑 Touch your security key",
		"rasp02  ❌ Security key didn't sign error=timeout",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q, want %q", got, want)
	}
}
