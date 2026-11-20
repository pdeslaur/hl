package spec

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

func TestLoadLab(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("..", "..", "testdata", "lab"))
	if err != nil {
		t.Fatal(err)
	}

	kvm01, ok := s.Hosts["kvm01"]
	if !ok {
		t.Fatalf("no kvm01 in %v", s.HostNames())
	}
	if want := (bundle.Platform{Arch: "arm", StateDir: "/userdata/hl", Init: bundle.InitD}); kvm01.Platform != want {
		t.Errorf("platform = %+v, want %+v", kvm01.Platform, want)
	}
	if kvm01.SSH.Host != "kvm01.example.com" || kvm01.SSH.User != "root" || kvm01.SSH.Bastion != nil {
		t.Errorf("ssh = %+v, want root@kvm01.example.com, without a bastion", kvm01.SSH)
	}

	// A bastion's options stay raw, for its provider to decode.
	vps01, ok := s.Hosts["vps01"]
	if !ok {
		t.Fatalf("no vps01 in %v", s.HostNames())
	}
	want := `{"provider":"oci","id":"ocid1.bastion.oc1.phx.example","region":"us-phoenix-1","profile":"DEFAULT"}`
	if got := string(vps01.SSH.Bastion); got != want {
		t.Errorf("vps01's bastion = %s, want %s", got, want)
	}
	if got := strings.Join(kvm01.Cert.Domains, ","); got != "kvm01.example.com" {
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
	if err := json.Unmarshal(kvm01.Modules["lego"], &lego); err != nil {
		t.Fatal(err)
	}
	if lego.Module != "lego" || lego.Home != "/userdata/lego" || lego.DeployHook != "/userdata/lego/install-cert" ||
		lego.DNS01Proxy.User != "kvm01" || strings.Join(lego.Domains, ",") != "kvm01.example.com" {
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
	if site.Name != "site" || site.Net != (Network{}) {
		t.Errorf("site = %+v", site)
	}

	if got, want := s.Networks["vpn"], (Network{VLAN: 20, MTU: 1384}); got != want {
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
		{"initd-services", "hosts.kvm01.services"},
		{"bad-domain", "hosts.kvm01.cert.domains.0"},
		{"unknown-field", "hosts.kvm01.sudo"},
		{"bad-platform", "hosts.kvm01.platform.init"},
		{"unknown-service", "gatus"},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			_, err := Load(context.Background(), filepath.Join("testdata", tc.dir))
			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error does not mention %q:\n%v", tc.want, err)
			}
		})
	}
}
