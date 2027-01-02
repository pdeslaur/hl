package chrony

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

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
