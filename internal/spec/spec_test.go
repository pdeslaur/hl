package spec

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

func TestLoadHomelab(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("..", "..", "..", "homelab"))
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
	if want := (SSH{Host: "kvm01.philde.net", User: "root"}); kvm01.SSH != want {
		t.Errorf("ssh = %+v, want %+v", kvm01.SSH, want)
	}
	if got := strings.Join(kvm01.Cert.Domains, ","); got != "kvm01.philde.net" {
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
		lego.DNS01Proxy.User != "kvm01" || strings.Join(lego.Domains, ",") != "kvm01.philde.net" {
		t.Errorf("lego = %+v", lego)
	}

	// A service gets its name and its network's definition from the spec.
	var seerr struct {
		Name string  `json:"name"`
		Net  Network `json:"net"`
	}
	if err := json.Unmarshal(s.Services["seerr"], &seerr); err != nil {
		t.Fatal(err)
	}
	if want := (Network{Link: "eth0"}); seerr.Name != "seerr" || seerr.Net != want {
		t.Errorf("seerr = %+v", seerr)
	}

	if got, want := s.Networks["mullvad"], (Network{VLAN: 20, MTU: 1384, Link: "eth0"}); got != want {
		t.Errorf("mullvad = %+v, want %+v", got, want)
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
