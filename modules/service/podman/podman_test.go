package podman

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// TestRender checks that podman is installed, its user API units are masked,
// and user@.service delegates pids, memory and cpu with memory accounting on
// (overriding SUSE's 20-defaults-SUSE.conf and DefaultMemoryAccounting=no).
func TestRender(t *testing.T) {
	host := modules.Host{Name: "mini01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Transactional}}
	bun := &bundle.Bundle{}
	if err := new(Podman).Render(host, modules.NewBuilder(bun, "podman", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(bun.Packages, "podman") {
		t.Errorf("packages = %v, want podman", bun.Packages)
	}
	files := map[string]bundle.File{}
	for _, f := range bun.Files {
		files[f.Path] = f
	}
	for _, u := range []string{"/etc/systemd/user/podman.socket", "/etc/systemd/user/podman.service"} {
		f, ok := files[u]
		if !ok {
			t.Errorf("missing masked unit %s", u)
			continue
		}
		if len(f.Parts) != 0 {
			t.Errorf("%s has %d parts, want empty mask", u, len(f.Parts))
		}
	}
	f, ok := files[DelegateDropIn]
	if !ok {
		t.Fatalf("missing %s", DelegateDropIn)
	}
	if f.Reloads == nil || f.Reloads.Init != bundle.Systemd || f.Reloads.User != "" {
		t.Errorf("Reloads = %+v, want system systemd manager", f.Reloads)
	}
	var text strings.Builder
	for _, p := range f.Parts {
		text.WriteString(p.Text)
	}
	got := text.String()
	for _, want := range []string{"[Service]", "Delegate=pids memory cpu", "MemoryAccounting=yes"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q", DelegateDropIn, got, want)
		}
	}
	var hasDir bool
	for _, d := range bun.Dirs {
		if d.Path == "/etc/systemd/system/user@.service.d" {
			hasDir = true
		}
	}
	if !hasDir {
		t.Errorf("dirs = %+v, want /etc/systemd/system/user@.service.d", bun.Dirs)
	}
}
