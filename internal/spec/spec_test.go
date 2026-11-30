package spec

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
)

func TestLoadLab(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("..", "..", "testdata", "lab"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	console, ok := s.Hosts["console"]
	if !ok {
		t.Fatalf("no console in %v", s.HostNames())
	}
	if want := (bundle.Platform{Arch: "arm", StateDir: "/userdata/hl", Init: bundle.InitD, LSM: bundle.NoLSM}); console.Platform != want {
		t.Errorf("platform = %+v, want %+v", console.Platform, want)
	}
	if console.SSH.Host != "console.example.com" || console.SSH.User != "root" || console.SSH.Bastion != nil {
		t.Errorf("ssh = %+v, want root@console.example.com, without a bastion", console.SSH)
	}

	// A bastion's options stay raw, for its provider to decode.
	relay, ok := s.Hosts["relay"]
	if !ok {
		t.Fatalf("no relay in %v", s.HostNames())
	}
	want := `{"provider":"oci","id":"ocid1.bastion.oc1.iad.example","region":"us-ashburn-1","profile":"DEFAULT"}`
	if got := string(relay.SSH.Bastion); got != want {
		t.Errorf("relay's bastion = %s, want %s", got, want)
	}
	if got := strings.Join(console.Cert.Domains, ","); got != "console.example.com" {
		t.Errorf("cert domains = %s", got)
	}

	// Defaults and wiring between instances come from CUE.
	var lego struct {
		Module     string   `json:"module"`
		Home       string   `json:"home"`
		Domains    []string `json:"domains"`
		DeployHook string   `json:"deployHook"`
		DNS01Proxy struct {
			User string `json:"user"`
		} `json:"dns01proxy"`
	}
	if err := json.Unmarshal(console.Modules["lego"], &lego); err != nil {
		t.Fatal(err)
	}
	if lego.Module != "certs.lego" || lego.Home != "/userdata/lego" || lego.DeployHook != "/userdata/lego/install-cert" ||
		lego.DNS01Proxy.User != "console" || strings.Join(lego.Domains, ",") != "console.example.com" {
		t.Errorf("lego = %+v", lego)
	}

	// A service gets its name and its network's definition from the spec.
	var site struct {
		Name string  `json:"name"`
		Net  Network `json:"net"`
	}
	if err := json.Unmarshal(s.Services["site"], &site); err != nil {
		t.Fatal(err)
	}
	if site.Name != "site" || site.Net.Macvlan == nil || *site.Net.Macvlan != (Macvlan{}) || site.Net.Host != nil {
		t.Errorf("site = %+v", site)
	}

	// A host runs the services that name it.
	if got := strings.Join(slices.Sorted(slices.Values(s.Hosts["pi01"].Services)), ","); got != "dns01proxy,media,site,whoami" {
		t.Errorf("pi01's services = %s, want dns01proxy,media,site,whoami", got)
	}

	if got, want := s.Networks["vpn"].Macvlan, (Macvlan{VLAN: 20, MTU: 1384}); got == nil || *got != want {
		t.Errorf("vpn = %+v, want %+v", got, want)
	}

	// A host's link defaults to eth0.
	if pi01, pi02 := s.Hosts["pi01"].Link, s.Hosts["pi02"].Link; pi01 != "eth0" || pi02 != "end0" {
		t.Errorf("links = %q, %q, want eth0, end0", pi01, pi02)
	}
}

func TestLoadRejects(t *testing.T) {
	for _, tc := range []struct {
		dir  string
		want string
	}{
		{"initd-services", "_systemd.gatus"},
		{"bad-domain", "hosts.console.cert.domains.0"},
		{"unknown-field", "hosts.console.sudo"},
		{"bad-platform", "hosts.console.platform.init"},
		{"debian-netconfig", "hosts.pi01.platform.netconfig"},
		{"unknown-host", "pi09"},
		{"duplicate-uid", "_uids"},
		{"shared-name", "_names.pi01"},
		{"shared-port", `_ports."pi01:8080"`},
		{"mtls-one-end", "gatus->radarr"},
		{"mtls-undeclared", "gatus->radarr"},
		{"unknown-top-level", "domain"},
		{"shim-vlan", `_shims."pi01.dmz"`},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			_, err := Load(context.Background(), filepath.Join("testdata", tc.dir), t.TempDir())
			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error does not mention %q:\n%v", tc.want, err)
			}
		})
	}
}
