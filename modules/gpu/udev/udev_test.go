package udev

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// TestRule checks that the rule opens render nodes alone, and that udev
// applies it to the nodes already present.
func TestRule(t *testing.T) {
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}}
	bun := &bundle.Bundle{}
	if err := new(Udev).Render(host, modules.NewBuilder(bun, "gpu", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(bun.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(bun.Files))
	}
	f := bun.Files[0]
	if f.Path != Rule {
		t.Errorf("path = %s, want %s", f.Path, Rule)
	}
	var text strings.Builder
	for _, p := range f.Parts {
		text.WriteString(p.Text)
	}
	if got := text.String(); !strings.Contains(got, `KERNEL=="renderD*"`) || !strings.Contains(got, `MODE="0666"`) || strings.Contains(got, "card") {
		t.Errorf("rule = %q, want render nodes alone made 0666", got)
	}
	if trig := strings.Join(f.Trigger, " "); !strings.Contains(trig, "udevadm trigger --subsystem-match=drm") {
		t.Errorf("trigger = %q, want udev to apply the rule to present nodes", trig)
	}
}

// TestNeedsSystemd refuses a host whose udev isn't systemd's.
func TestNeedsSystemd(t *testing.T) {
	host := modules.Host{Name: "kvm", Platform: bundle.Platform{Init: bundle.InitD}}
	err := new(Udev).Render(host, modules.NewBuilder(&bundle.Bundle{}, "gpu", map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "needs systemd's udev") {
		t.Errorf("err = %v, want systemd required", err)
	}
}
