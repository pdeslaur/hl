package network_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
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
	for name, m := range map[string]modules.Module{
		"netplan":        &netplan.Netplan{VLANs: vlans},
		"networkmanager": &networkmanager.NetworkManager{VLANs: vlans},
	} {
		t.Run(name, func(t *testing.T) {
			host := modules.Host{Name: "test", Link: "enp1s0", Platform: bundle.Platform{Init: bundle.Systemd}}
			bun := &bundle.Bundle{}
			b := modules.NewBuilder(bun, "vlans", map[string]string{})
			if err := m.Render(host, b); err != nil {
				t.Fatal(err)
			}
			if err := b.Err(); err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(bun.Files, func(f bundle.File) bool { return f.Path == network.SysctlPath })
			if i < 0 {
				t.Fatalf("no %s", network.SysctlPath)
			}
			f := bun.Files[i]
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
