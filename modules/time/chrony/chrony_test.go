package chrony

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/moduletest"
)

// TestServers checks that the config uses every server of a list.
func TestServers(t *testing.T) {
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	servers := []string{"time.cloudflare.com", "nts.netnod.se"}
	bun := &bundle.Bundle{}
	if err := (&Chrony{Servers: servers}).Render(host, modules.NewBuilder(bun, "time", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(bun.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(bun.Files))
	}
	var text strings.Builder
	for _, p := range bun.Files[0].Parts {
		text.WriteString(p.Text)
	}
	lines := strings.Split(text.String(), "\n")
	for _, s := range servers {
		if want := "server " + s + " iburst nts"; !slices.Contains(lines, want) {
			t.Errorf("config has no line %q:\n%s", want, text.String())
		}
	}
}

// TestNeedsPackageManager refuses a host without a package manager, and plans
// nothing for it.
func TestNeedsPackageManager(t *testing.T) {
	host := modules.Host{Name: "kvm", Platform: bundle.Platform{Init: bundle.InitD}}
	bun := &bundle.Bundle{}
	err := (&Chrony{Servers: []string{"time.example.com"}}).Render(host, modules.NewBuilder(bun, "time", map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "needs a package manager, which kvm's") {
		t.Errorf("err = %v, want a package manager required of kvm", err)
	}
	if len(bun.Packages)+len(bun.Files)+len(bun.Units) != 0 {
		t.Errorf("packages = %v, files = %v, units = %v, want none", bun.Packages, bun.Files, bun.Units)
	}
}

// TestServerValues checks which servers #Chrony accepts: a host needs at least
// one, and a space or line break would add settings to chrony's config.
func TestServerValues(t *testing.T) {
	def := moduletest.Definition(t, ".", "#Chrony")
	check := func(servers []string) error {
		v := cuecontext.New().Encode(map[string]any{"servers": servers})
		return def.Unify(v).Validate(cue.Concrete(true))
	}
	for _, servers := range [][]string{
		{"time.example.com"},
		{"time.cloudflare.com", "nts.netnod.se"},
	} {
		if err := check(servers); err != nil {
			t.Errorf("%q refused: %v", servers, err)
		}
	}
	for _, servers := range [][]string{
		{},
		{""},
		{"Time.example.com"},
		{"time.example.com port 123"},
		{"time.example.com\nallow all"},
		{"a\n"},
		{"time.example.com", "nts.netnod.se port 123"},
	} {
		if check(servers) == nil {
			t.Errorf("%q accepted", servers)
		}
	}
}

// TestRenderChecksServers refuses the servers #Chrony refuses, for a spec that
// doesn't use it, and plans nothing for them.
func TestRenderChecksServers(t *testing.T) {
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	for _, tt := range []struct {
		servers []string
		bad     string // the value the error shows
	}{
		{servers: []string{""}},
		{servers: []string{"time.example.com port 123"}, bad: "time.example.com port 123"},
		{servers: []string{"time.example.com\nallow all"}, bad: "time.example.com\nallow all"},
		{servers: []string{"time.example.com\n"}, bad: "time.example.com\n"},
		{servers: []string{"Time.example.com"}, bad: "Time.example.com"},
		{servers: []string{"time.example.com", "nts.example.com #"}, bad: "nts.example.com #"},
	} {
		bun := &bundle.Bundle{}
		err := (&Chrony{Servers: tt.servers}).Render(host, modules.NewBuilder(bun, "time", map[string]string{}))
		if want := fmt.Sprintf("servers hold %q", tt.bad); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %s", tt.servers, err, want)
		}
		if !reflect.DeepEqual(bun, &bundle.Bundle{}) {
			t.Errorf("%q: bundle = %+v, want it empty", tt.servers, bun)
		}
	}

	for _, servers := range [][]string{nil, {}} {
		bun := &bundle.Bundle{}
		err := (&Chrony{Servers: servers}).Render(host, modules.NewBuilder(bun, "time", map[string]string{}))
		if err == nil || !strings.Contains(err.Error(), "servers are empty") {
			t.Errorf("%#v: err = %v, want servers required", servers, err)
		}
		if !reflect.DeepEqual(bun, &bundle.Bundle{}) {
			t.Errorf("%#v: bundle = %+v, want it empty", servers, bun)
		}
	}

	for _, servers := range [][]string{
		{"time.example.com"},
		{"time.cloudflare.com", "192.0.2.1"},
	} {
		bun := &bundle.Bundle{}
		if err := (&Chrony{Servers: servers}).Render(host, modules.NewBuilder(bun, "time", map[string]string{})); err != nil {
			t.Errorf("%q refused: %v", servers, err)
		}
		if len(bun.Files) != 1 {
			t.Errorf("%q: files = %d, want 1", servers, len(bun.Files))
		}
	}
}
