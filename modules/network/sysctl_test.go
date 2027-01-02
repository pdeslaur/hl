package network_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network"
)

// TestSysctls checks that both renderers keep the host off each VLAN, and
// leave the link's own settings alone.
func TestSysctls(t *testing.T) {
	vlans := []modules.VLAN{{ID: 10}, {ID: 20, MTU: 1400}}
	want := []string{
		"net/ipv4/conf/enp1s0.10/arp_ignore = 8",
		"net/ipv4/conf/enp1s0.10/rp_filter = 1",
		"net/ipv6/conf/enp1s0.10/disable_ipv6 = 1",
		"net/ipv4/conf/enp1s0.20/arp_ignore = 8",
		"net/ipv4/conf/enp1s0.20/rp_filter = 1",
		"net/ipv6/conf/enp1s0.20/disable_ipv6 = 1",
	}
	for renderer, r := range renderers {
		t.Run(renderer, func(t *testing.T) {
			files, err := render(r.new(vlans), "enp1s0")
			if err != nil {
				t.Fatal(err)
			}
			f, ok := files[network.SysctlPath]
			if !ok {
				t.Fatalf("no %s", network.SysctlPath)
			}
			var text strings.Builder
			for _, p := range f.Parts {
				text.WriteString(p.Text)
			}
			var got []string
			for line := range strings.Lines(text.String()) {
				if !strings.HasPrefix(line, "#") {
					got = append(got, strings.TrimSpace(line))
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("settings = %q, want %q", got, want)
			}
			// -e: the VLANs of a new host don't exist yet.
			if trig := strings.Join(f.Trigger, " "); trig != "sysctl -e -p "+network.SysctlPath {
				t.Errorf("trigger = %q, want it to skip missing interfaces", trig)
			}
		})
	}
}
