package systemd

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// TestRender checks the drop-in, and that systemd applies it only where
// there is a watchdog.
func TestRender(t *testing.T) {
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}}
	bun := &bundle.Bundle{}
	if err := (&Watchdog{Timeout: "30s"}).Render(host, modules.NewBuilder(bun, "watchdog", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(bun.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(bun.Files))
	}
	f := bun.Files[0]
	if f.Path != Conf {
		t.Errorf("path = %s, want %s", f.Path, Conf)
	}
	var text strings.Builder
	for _, p := range f.Parts {
		text.WriteString(p.Text)
	}
	if got, want := text.String(), "[Manager]\nRuntimeWatchdogSec=30s\n"; got != want {
		t.Errorf("drop-in = %q, want %q", got, want)
	}
	trigger := strings.Join(f.Trigger, " ")
	check, reexec := strings.Index(trigger, "test -c /dev/watchdog0"), strings.Index(trigger, "systemctl daemon-reexec")
	if check < 0 || reexec < check {
		t.Errorf("trigger = %q, want the device checked, then systemd re-executed", trigger)
	}
}

// TestNeedsSystemd refuses a host without systemd.
func TestNeedsSystemd(t *testing.T) {
	host := modules.Host{Name: "kvm", Platform: bundle.Platform{Init: bundle.InitD}}
	err := new(Watchdog).Render(host, modules.NewBuilder(&bundle.Bundle{}, "watchdog", map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "needs systemd") {
		t.Errorf("err = %v, want systemd required", err)
	}
}
