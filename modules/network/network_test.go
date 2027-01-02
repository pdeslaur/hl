package network_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
)

// renderers are the implementations, each with the file it writes for the
// interface name.
var renderers = map[string]struct {
	new  func([]modules.VLAN) modules.Module
	path func(name string) string
}{
	"netplan": {
		func(vs []modules.VLAN) modules.Module { return &netplan.Netplan{VLANs: vs} },
		func(string) string { return netplan.Path },
	},
	"networkmanager": {
		func(vs []modules.VLAN) modules.Module { return &networkmanager.NetworkManager{VLANs: vs} },
		func(name string) string { return networkmanager.Dir + "/" + name + ".nmconnection" },
	},
}

// render returns the files m adds for a host with the link, by path.
func render(m modules.Module, link string) (map[string]bundle.File, error) {
	var b bundle.Bundle
	mb := modules.NewBuilder(&b, "vlans", map[string]string{})
	err := m.Render(modules.Host{Name: "h", Link: link}, mb)
	if err == nil {
		err = mb.Err()
	}
	files := map[string]bundle.File{}
	for _, f := range b.Files {
		files[f.Path] = f
	}
	return files, err
}

func TestRender(t *testing.T) {
	for renderer, r := range renderers {
		for _, tc := range []struct {
			link string
			id   int
			name string
		}{
			{"eth0", 1, "eth0.1"},
			{"enp1s0", 4094, "enp1s0.4094"},
			{"bond0.20", 10, "bond0.20.10"},
			{"abcdefghijkl", 10, "abcdefghijkl.10"}, // 15 characters
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				files, err := render(r.new([]modules.VLAN{{ID: tc.id}}), tc.link)
				if err != nil {
					t.Fatal(err)
				}
				got := slices.Sorted(maps.Keys(files))
				want := []string{network.SysctlPath, r.path(tc.name)}
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("files = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestRenderRejects(t *testing.T) {
	for renderer, r := range renderers {
		for _, tc := range []struct {
			name string
			link string
			id   int
			want string
		}{
			{"command", "eth0;id>/tmp/pwn;", 10, "isn't an interface name"},
			{"path", "../../cron.d/x", 10, "isn't an interface name"},
			{"line", "eth0\nmethod=auto", 10, "isn't an interface name"},
			{"trailing newline", "eth0\n", 10, "isn't an interface name"},
			{"yaml", "eth0: {}", 10, "isn't an interface name"},
			{"option", "-eth0", 10, "isn't an interface name"},
			{"empty", "", 10, "isn't an interface name"},
			{"id 0", "eth0", 0, "VLAN 0 isn't from 1 to 4094"},
			{"id 4095", "eth0", 4095, "VLAN 4095 isn't from 1 to 4094"},
			{"16 characters", "abcdefghijklm", 10, `link "abcdefghijklm" is too long for VLAN 10`},
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				files, err := render(r.new([]modules.VLAN{{ID: tc.id}}), tc.link)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("err = %v, want %q", err, tc.want)
				}
				if len(files) != 0 {
					t.Errorf("files = %+v, want none", files)
				}
			})
		}
	}
}

// The path and the name reach the shell as arguments, not in its script.
func TestNetworkManagerTrigger(t *testing.T) {
	files, err := render(&networkmanager.NetworkManager{VLANs: []modules.VLAN{{ID: 10}}}, "eth0")
	if err != nil {
		t.Fatal(err)
	}
	const path = "/etc/NetworkManager/system-connections/eth0.10.nmconnection"
	f, ok := files[path]
	if !ok {
		t.Fatalf("no %s", path)
	}
	want := []string{"sh", "-c", `nmcli connection load "$1" && nmcli connection up id "$2"`, "_", path, "eth0.10"}
	if !slices.Equal(f.Trigger, want) {
		t.Errorf("trigger = %q, want %q", f.Trigger, want)
	}
}
