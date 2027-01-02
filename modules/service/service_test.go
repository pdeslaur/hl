package service

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/modules/cloudflarests"
	"github.com/pdeslaur/hl/modules/credentials"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/modules/edge/cloudflared"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/https/caddy"
	"github.com/pdeslaur/hl/modules/mesh"
	"github.com/pdeslaur/hl/modules/mesh/tailscale"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/mtls/ghostunnel"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/pod"
)

// stsACME answers DNS-01 challenges through cloudflare-sts.
var stsACME = caddy.ACME{DNS: &certs.ACMEDNS{CloudflareSTS: &struct{}{}}}

func renderService(t *testing.T, s *Service) error {
	t.Helper()
	_, err := renderOn(t, s, "eth0")
	return err
}

// renderOn renders s on a host with link, and returns the bundle, holding what
// it added before any error.
func renderOn(t *testing.T, s *Service, link string) (*bundle.Bundle, error) {
	t.Helper()
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: link}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		return b, err
	}
	return b, mb.Err()
}

// lab is the identity of the lab the tests' services are in.
var lab = func() *spire.Lab {
	l := &spire.Lab{TrustDomain: "td", Domain: "example"}
	l.Server.Service = "broker"
	return l
}()

// identity gives s a workload identity, or the one it has, in a lab with
// identity.
func identity(s *Service) {
	if w, ok := modules.Find[*workloadidentity.WorkloadIdentity](s.Facets); ok {
		w.Impl = &spire.Identity{Lab: lab}
		return
	}
	s.Facets = append(s.Facets, &workloadidentity.WorkloadIdentity{Impl: &spire.Identity{Lab: lab}})
}

// noIdentity takes s's workload identity away.
func noIdentity(s *Service) {
	s.Facets = slices.DeleteFunc(s.Facets, func(f modules.Facet) bool {
		_, ok := f.(*workloadidentity.WorkloadIdentity)
		return ok
	})
}

// derive adds a derived secret, and what derived secrets need, to s.
func derive(s *Service, name string, secret PodmanSecret) {
	s.Secrets = map[string]PodmanSecret{name: secret}
	identity(s)
}

// cloudflareSTS adds what the sidecars acting through cloudflare-sts need to
// s.
func cloudflareSTS(s *Service) {
	identity(s)
	s.Facets = append(s.Facets, &cloudflarests.CloudflareSTS{URL: "https://cloudflare-sts.example"})
}

func TestReferencesAreChecked(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Service)
		want string
	}{{
		name: "unknown dependency",
		edit: func(s *Service) { s.Containers["app"] = Container{Image: "x.io/a", After: []string{"vpn"}} },
		want: `depends on "vpn"`,
	}, {
		name: "itself",
		edit: func(s *Service) { s.Containers["app"] = Container{Image: "x.io/a", Requires: []string{"app"}} },
		want: `depends on "app"`,
	}, {
		name: "unknown reload",
		edit: func(s *Service) { s.Containers["app"] = Container{Image: "x.io/a", Reloads: []string{"db"}} },
		want: `depends on "db"`,
	}, {
		name: "reload without a signal",
		edit: func(s *Service) {
			s.Containers["keys"] = Container{Image: "x.io/k", Reloads: []string{"app"}}
		},
		want: `reloads "app", which sets no reloadSignal`,
	}, {
		name: "workload API without workloadidentity",
		edit: func(s *Service) {
			noIdentity(s)
			s.Containers["app"] = Container{Image: "x.io/a", WorkloadAPI: true}
		},
		want: "uses the Workload API, but svc sets no workloadidentity",
	}, {
		name: "JWT-SVID without workloadidentity",
		edit: func(s *Service) {
			noIdentity(s)
			s.Containers["app"] = Container{Image: "x.io/a", JWTSVID: &JWTSVID{Audience: "aud", Path: "/run/token"}}
		},
		want: "sets jwtSVID, but svc sets no workloadidentity",
	}, {
		name: "unknown secret",
		edit: func(s *Service) {
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"TOKEN,type=env"}}
		},
		want: `uses secret "TOKEN"`,
	}, {
		name: "routes with auth",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 80, Domains: []string{"svc.example"}, Auth: &https.Auth{ClientID: "id", ClientSecret: &modules.Secret{Op: "SECRET"}},
				Routes: []https.Route{{Port: 81, Paths: []string{"/api*"}}}})
		},
		want: "routes would bypass auth",
	}, {
		name: "https without workloadidentity",
		edit: func(s *Service) {
			noIdentity(s)
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 80, Domains: []string{"svc.example"}})
		},
		want: "sets no workloadidentity, which its https",
	}, {
		name: "https without cloudflareSTS",
		edit: func(s *Service) {
			s.Facets = slices.DeleteFunc(s.Facets, func(f modules.Facet) bool {
				_, ok := f.(*cloudflarests.CloudflareSTS)
				return ok
			})
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 80, Domains: []string{"svc.example"}})
		},
		want: "sets no cloudflareSTS, which its https",
	}, {
		name: "auth without client authentication",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 80, Domains: []string{"svc.example"}, Auth: &https.Auth{ClientID: "id"}})
		},
		want: "sets neither clientSecret nor clientAssertion",
	}, {
		name: "bcrypt without hmac",
		edit: func(s *Service) {
			s.Files = map[string]File{"config": {Parts: []SecretPart{{Op: "KEY", Bcrypt: true}}}}
		},
		want: "hmac is unset",
	}, {
		name: "container named as a sidecar",
		edit: func(s *Service) {
			s.Containers["mtls-b"] = Container{Image: "x.io/a"}
			s.Facets = append(s.Facets, &mtls.MTLS{Calls: map[string]mtls.Call{"b": {LocalPort: 19000, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}}, Impl: &ghostunnel.Ghostunnel{}})
		},
		want: "container mtls-b has the name of a ghostunnel sidecar",
	}, {
		name: "container named as the tunnel's sidecar",
		edit: func(s *Service) {
			s.Containers["cloudflared"] = Container{Image: "x.io/a"}
			s.Facets = append(s.Facets, &edge.Edge{Impl: &cloudflared.Cloudflared{Token: &modules.Secret{Op: "Svc/TUNNEL_TOKEN"}}})
		},
		want: "svc-cloudflared.container is added twice",
	}, {
		name: "tunnel id without workloadidentity",
		edit: func(s *Service) {
			cloudflareSTS(s)
			noIdentity(s)
			s.Facets = append(s.Facets, &edge.Edge{Domains: []string{"svc.example"}, Impl: &cloudflared.Cloudflared{ID: "00000000-0000-4000-8000-000000000001", Port: 8080}})
		},
		want: "sets no workloadidentity",
	}, {
		name: "derived secret mounted",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY"}}
		},
		want: "list it with type=env",
	}, {
		name: "derived secret with podman's options",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,uid=1000"}}
		},
		want: `option "uid=1000"`,
	}, {
		name: "derived secret named as no variable",
		edit: func(s *Service) {
			derive(s, "API-KEY", PodmanSecret{Derive: &Derive{Name: "API-KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"API-KEY,type=env"}}
		},
		want: `container app: derived secret API-KEY: "API-KEY" isn't a valid variable name`,
	}, {
		name: "derived secret with a path as target",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,target=/../OTHER"}}
		},
		want: `"/../OTHER" isn't a valid variable name`,
	}, {
		name: "derived secret with = in its target",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,target=A=B"}}
		},
		want: `"A=B" isn't a valid variable name`,
	}, {
		name: "derived secret with a newline in its target",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,target=X\nShmSize=1g"}}
		},
		want: `"X\nShmSize=1g" isn't a valid variable name`,
	}, {
		name: "derived secret with a newline ending its target",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,target=X\n"}}
		},
		want: `"X\n" isn't a valid variable name`,
	}, {
		name: "derived secret with a digit starting its target",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env,target=1KEY"}}
		},
		want: `"1KEY" isn't a valid variable name`,
	}, {
		name: "derived secrets in the same file",
		edit: func(s *Service) {
			identity(s)
			s.Secrets = map[string]PodmanSecret{
				"API":     {Derive: &Derive{Name: "API"}},
				"API-KEY": {Derive: &Derive{Name: "API-KEY"}},
			}
			s.Containers["a"] = Container{Image: "x.io/a", Secrets: []string{"API-KEY,type=env"}}
			s.Containers["b"] = Container{Image: "x.io/b", Secrets: []string{"API,type=env,target=KEY"}}
		},
		want: `svc: container a: derived secret API-KEY: "API-KEY" isn't a valid variable name`,
	}, {
		name: "derived secret beside a 1Password field",
		edit: func(s *Service) {
			derive(s, "URL", PodmanSecret{Parts: []SecretPart{{Op: "Svc/USER"}, {Derive: &Derive{Name: "PASSWORD"}}}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"URL,type=env"}}
		},
		want: "joins a derived secret with the secret Svc/USER",
	}, {
		name: "derived secret joined with text holding a newline",
		edit: func(s *Service) {
			derive(s, "URL", PodmanSecret{Parts: []SecretPart{{Text: "a\nOTHER=b"}, {Derive: &Derive{Name: "PASSWORD"}}}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"URL,type=env"}}
		},
		want: `text "a\nOTHER=b" spans lines, which an env file can't hold`,
	}, {
		name: "derived secret joined with text holding a carriage return",
		edit: func(s *Service) {
			derive(s, "URL", PodmanSecret{Parts: []SecretPart{{Text: "a\rOTHER=b"}, {Derive: &Derive{Name: "PASSWORD"}}}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"URL,type=env"}}
		},
		want: `text "a\rOTHER=b" spans lines, which an env file can't hold`,
	}, {
		name: "derived secret joined with text holding a NUL",
		edit: func(s *Service) {
			derive(s, "URL", PodmanSecret{Parts: []SecretPart{{Text: "a\x00OTHER=b"}, {Derive: &Derive{Name: "PASSWORD"}}}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"URL,type=env"}}
		},
		want: `text "a\x00OTHER=b" spans lines, which an env file can't hold`,
	}, {
		name: "derived secret in a file",
		edit: func(s *Service) {
			s.Files = map[string]File{"config": {Parts: []SecretPart{{Derive: &Derive{Name: "KEY"}}}}}
		},
		want: "only containers read derived secrets",
	}, {
		name: "derived secret in a lab without identity",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			// Its implementation without the lab's identity, as hl.#Lab
			// leaves it in a lab without one.
			w, _ := modules.Find[*workloadidentity.WorkloadIdentity](s.Facets)
			w.Impl = &spire.Identity{}
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env"}}
		},
		want: "svc uses a SPIFFE ID, but the lab sets no identity",
	}, {
		name: "credential for a missing container",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &credentials.Credentials{"master": {Container: "broker", Path: "/master"}})
		},
		want: "credential master: no container broker",
	}, {
		name: "credential for a named user",
		edit: func(s *Service) {
			s.Containers["app"] = Container{Image: "x.io/a", User: "app", Group: "10001"}
			s.Facets = append(s.Facets, &credentials.Credentials{"master": {Container: "app", Path: "/master"}})
		},
		want: `user and group must be numeric, not "app"`,
	}, {
		name: "image pinned by digest, auto-updated",
		edit: func(s *Service) {
			s.Containers["app"] = Container{Image: "x.io/a:latest@sha256:0123", AutoUpdate: "registry"}
		},
		want: `pins its image by digest: set autoUpdate: "off"`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{Name: "svc", UID: 2099, Network: "internal", Net: Network{Macvlan: &Macvlan{}},
				Containers: map[string]Container{"app": {Image: "x.io/a"}}}
			cloudflareSTS(s)
			tc.edit(s)
			if err := renderService(t, s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestDerivedEnvFile checks that a secret's name may hold hyphens when its
// target is a valid variable.
func TestDerivedEnvFile(t *testing.T) {
	for line, want := range map[string]fetchFile{
		"API_KEY,type=env":                {Name: "API_KEY.env", Variable: "API_KEY"},
		"API-KEY,type=env,target=API_KEY": {Name: "API-KEY-API_KEY.env", Variable: "API_KEY"},
	} {
		s := &Service{Name: "svc", UID: 2099, Network: "internal", Net: Network{Macvlan: &Macvlan{}}, Sidecars: Sidecars{Keybroker: "x.io/keybroker"}}
		name, _, _ := strings.Cut(line, ",")
		derive(s, name, PodmanSecret{Derive: &Derive{Name: name}})
		s.Containers = map[string]Container{"app": {Image: "x.io/a", Secrets: []string{line}}}
		if err := renderService(t, s); err != nil {
			t.Errorf("%s: %v", line, err)
		}
		f, err := derivedEnvFile(line)
		if err != nil || f.Name != want.Name || f.Variable != want.Variable {
			t.Errorf("%s: file %+v, err %v, want %+v", line, f, err, want)
		}
	}
}

func TestNetworkFitsOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Service)
		want string
	}{{
		name: "ports on a macvlan",
		edit: func(s *Service) { s.Network, s.Net, s.Ports = "lan", Network{Macvlan: &Macvlan{}}, []int{8080} },
		want: "on network lan, every port is the service's own",
	}, {
		name: "https on the default network",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{}, Port: 8080, Domains: []string{"svc.example.com"}})
		},
		want: "https needs a macvlan network",
	}, {
		name: "mtls on the default network",
		edit: func(s *Service) { s.Facets = append(s.Facets, &mtls.MTLS{}) },
		want: "mtls needs a macvlan network",
	}, {
		name: "credentials on the default network",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &credentials.Credentials{"key": {Container: "app", Path: "/key"}})
		},
		want: "credentials needs a macvlan network",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{Name: "svc", UID: 2099, Containers: map[string]Container{"app": {Image: "x.io/a"}}}
			tc.edit(s)
			if err := renderService(t, s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// namedService returns a service on a macvlan, with a container that has a JWT-SVID
// at path.
func namedService(name, network, container, path string) *Service {
	s := &Service{Name: name, UID: 2099, Network: network, Net: Network{Macvlan: &Macvlan{}},
		Containers: map[string]Container{container: {Image: "x.io/a", JWTSVID: &JWTSVID{Audience: "aud", Path: path}}}}
	identity(s)
	return s
}

func TestNamesAreAccepted(t *testing.T) {
	for _, tc := range []struct{ name, network, container, path string }{
		{"web", "lan", "app", "/token"},
		{"2fauth", "2", "_init", "/"},
		{"my_App.x", "Lan_1.x", "App_1.x", "/run/My_token/id.jwt"},
		{strings.Repeat("a", 32), "...", "-a", "/a%b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := renderService(t, namedService(tc.name, tc.network, tc.container, tc.path)); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestNamesAreRefused checks that values which would change the units, paths
// and commands holding them are refused before anything is added to the bundle.
func TestNamesAreRefused(t *testing.T) {
	refused := func(t *testing.T, s *Service, link string, want ...string) {
		t.Helper()
		b, err := renderOn(t, s, link)
		if err == nil {
			t.Fatal("Render succeeded, want an error")
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("err = %v, want it to mention %s", err, w)
			}
		}
		if !reflect.DeepEqual(b, &bundle.Bundle{}) {
			t.Errorf("bundle = %+v, want it empty", b)
		}
	}
	words := []string{".", "..", "../../cron.d/x", "a/b", "a b", "a\n", "a\nb", "a\x00", "a%h", "a;id", "a$b", "a'b", `a"b`, "é"}
	for _, v := range append(words, "", "web';id;'", "_a", ".a", "-a", strings.Repeat("a", 33)) {
		t.Run(fmt.Sprintf("name %q", v), func(t *testing.T) {
			refused(t, namedService(v, "lan", "app", "/token"), "eth0", fmt.Sprintf("service name %q", v))
		})
	}
	for _, v := range words {
		t.Run(fmt.Sprintf("network %q", v), func(t *testing.T) {
			refused(t, namedService("web", v, "app", "/token"), "eth0", fmt.Sprintf("web: network %q", v))
		})
	}
	for _, v := range append(words, "") {
		t.Run(fmt.Sprintf("container %q", v), func(t *testing.T) {
			refused(t, namedService("web", "lan", v, "/token"), "eth0", fmt.Sprintf("web: container %q", v))
		})
	}
	for _, v := range []string{"", "token", "/token:rw", "/a b", "/a\tb", "/a\n", "/a\u0085", "/a\u00a0b", "/a\x7f"} {
		t.Run(fmt.Sprintf("path %q", v), func(t *testing.T) {
			refused(t, namedService("web", "lan", "app", v), "eth0", fmt.Sprintf("web: container app: jwtSVID.path %q", v))
		})
	}
	for _, v := range []string{"", "eth0;id;", "../../cron.d/x"} {
		t.Run(fmt.Sprintf("link %q", v), func(t *testing.T) {
			refused(t, namedService("web", "lan", "app", "/token"), v, fmt.Sprintf("web: link %q", v))
		})
	}
	t.Run("link too long for the VLAN", func(t *testing.T) {
		s := namedService("web", "lan", "app", "/token")
		s.Net.Macvlan.VLAN = 20
		refused(t, s, "abcdefghijklm", "web: link", "VLAN 20")
	})
}

// TestLinkIsUnusedOffMacvlan checks that a service that doesn't use the
// host's link renders whatever it is.
func TestLinkIsUnusedOffMacvlan(t *testing.T) {
	s := &Service{Name: "web", UID: 2099, Containers: map[string]Container{"app": {Image: "x.io/a"}}}
	if _, err := renderOn(t, s, ""); err != nil {
		t.Error(err)
	}
}

// TestDefaultNetwork checks that a service on podman's default network gets
// none of a macvlan's units, and publishes its ports.
func TestDefaultNetwork(t *testing.T) {
	s := &Service{Name: "svc", UID: 2099, Ports: []int{8080, 9090}, Containers: map[string]Container{"app": {Image: "x.io/a"}}}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		t.Fatal(err)
	}
	for _, u := range b.Units {
		if strings.Contains(u.Name, "netns") || strings.Contains(u.Name, "network") || strings.Contains(u.Name, "dhcp") {
			t.Errorf("unit %s on the default network", u.Name)
		}
	}
	for _, p := range b.Packages {
		if p == "isc-dhcp-client" {
			t.Error("isc-dhcp-client on the default network")
		}
	}
	var pod string
	for _, f := range b.Files {
		if strings.HasSuffix(f.Path, "/svc.pod") {
			for _, p := range f.Parts {
				pod += p.Text
			}
		}
	}
	for _, want := range []string{"PublishPort=8080:8080\n", "PublishPort=9090:9090\n"} {
		if !strings.Contains(pod, want) {
			t.Errorf("pod doesn't hold %q:\n%s", want, pod)
		}
	}
	for _, unwanted := range []string{"Network=", "network-ready"} {
		if strings.Contains(pod, unwanted) {
			t.Errorf("pod holds %q:\n%s", unwanted, pod)
		}
	}
}

// TestLateNetworkRecovers checks that a netns holder or DHCP server minutes
// late, as after a power outage, delays a macvlan service's units instead of
// failing them for good: the waits outlast a slow boot, a retry of the
// network unit starts the units that failed with it, and a namespace ready
// late starts the pod.
func TestLateNetworkRecovers(t *testing.T) {
	s := &Service{Name: "svc", UID: 2099, Network: "lan", Net: Network{Macvlan: &Macvlan{}}, Containers: map[string]Container{"app": {Image: "x.io/a"}}}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range b.Files {
		for _, p := range f.Parts {
			files[f.Path] += p.Text
		}
	}
	for path, wants := range map[string][]string{
		"/etc/systemd/system/network-svc-lan.service": {
			"Wants=dhcp-svc-lan.service svc-netns-bind.service\n",
			"Restart=on-failure\n",
			"TimeoutStartSec=15min\n",
		},
		"/etc/systemd/system/dhcp-svc-lan.service": {
			"TimeoutStartSec=15min\n",
		},
		"/home/svc/.config/systemd/user/svc-network-ready.service": {
			"Wants=svc-pod.service\n",
		},
	} {
		got, ok := files[path]
		if !ok {
			t.Errorf("no %s", path)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s doesn't hold %q:\n%s", path, want, got)
			}
		}
		if strings.Contains(got, "timeout 30") {
			t.Errorf("%s gives up after 30s:\n%s", path, got)
		}
	}
}

// TestHostNetwork checks that a service on the host's network shares its
// namespace: none of a macvlan's units, nothing published, and the options
// needing a namespace of its own refused.
func TestHostNetwork(t *testing.T) {
	host := func() *Service {
		return &Service{Name: "svc", UID: 2099, Network: "hostnet", Net: Network{Host: &struct{}{}},
			Containers: map[string]Container{"app": {Image: "x.io/a"}}}
	}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	if err := host().Render(h, modules.NewBuilder(b, "svc", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	for _, u := range b.Units {
		if strings.Contains(u.Name, "netns") || strings.Contains(u.Name, "network") || strings.Contains(u.Name, "dhcp") {
			t.Errorf("unit %s on the host's network", u.Name)
		}
	}
	var pod string
	for _, f := range b.Files {
		if strings.HasSuffix(f.Path, "/svc.pod") {
			for _, p := range f.Parts {
				pod += p.Text
			}
		}
	}
	if !strings.Contains(pod, "Network=host\n") || strings.Contains(pod, "network-ready") {
		t.Errorf("pod isn't on the host's network alone:\n%s", pod)
	}

	for _, tc := range []struct {
		name string
		edit func(*Service)
		want string
	}{
		{"ports", func(s *Service) { s.Ports = []int{8080} }, "on network hostnet, the host's, every port is the host's"},
		{"https", func(s *Service) { s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{}, Port: 8080}) }, "https needs a macvlan network"},
		{"no kind", func(s *Service) { s.Net = Network{} }, "network hostnet has no kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := host()
			tc.edit(s)
			if err := renderService(t, s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestFileNames checks that files take the names service.cue does, as
// TestLoadFileNames in internal/spec checks of the schema, and that a refused
// name leaves the bundle empty.
func TestFileNames(t *testing.T) {
	render := func(name string) (*bundle.Bundle, error) {
		s := &Service{Name: "svc", UID: 2099, Containers: map[string]Container{"app": {Image: "x.io/a"}},
			Files: map[string]File{"-first/ok": {Text: "x"}, name: {Text: "x"}}}
		b := &bundle.Bundle{}
		h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
		mb := modules.NewBuilder(b, s.Name, map[string]string{})
		if err := s.Render(h, mb); err != nil {
			return b, err
		}
		return b, mb.Err()
	}
	for _, name := range []string{"app.conf", "dir/app.conf", ".hidden", "..foo", "dir/...", ".dir/foo"} {
		t.Run(name, func(t *testing.T) {
			b, err := render(name)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(b.Files, func(f bundle.File) bool { return f.Path == "/home/svc/.config/"+name }) {
				t.Errorf("no file ~/.config/%s", name)
			}
		})
	}
	for _, name := range []string{".", "..", "./foo", "../foo", "dir/.", "dir/..", "", "/foo", "a/b/c", "../../../etc/foo", "foo\n"} {
		t.Run(fmt.Sprintf("rejects %q", name), func(t *testing.T) {
			b, err := render(name)
			if want := fmt.Sprintf("svc: file %q", name); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
			if len(b.Dirs) > 0 || len(b.Files) > 0 {
				t.Errorf("bundle has directories %v and files %v, want none", b.Dirs, b.Files)
			}
		})
	}
}

// TestHTTPSWithoutWorkloadIdentity checks that a service answering
// challenges with a Cloudflare token needs no SPIFFE: Caddy gets the token as
// a podman secret and no Workload API.
func TestHTTPSWithoutWorkloadIdentity(t *testing.T) {
	s := &Service{
		Name: "svc", UID: 2099,
		Network:    "lan",
		Net:        Network{Macvlan: &Macvlan{}},
		Facets:     []modules.Facet{&https.HTTPS{Port: 8080, Domains: []string{"svc.example"}, HTTP3: true, Impl: &caddy.Caddy{Image: "x.io/caddy", ACME: caddy.ACME{Email: "admin@example.com", DNS: &certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}}}}},
		Containers: map[string]Container{"app": {Image: "x.io/a"}},
	}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		t.Fatal(err)
	}
	if err := mb.Err(); err != nil {
		t.Fatal(err)
	}
	var proxy, caddyfile string
	for _, f := range b.Files {
		for _, p := range f.Parts {
			switch {
			case strings.HasSuffix(f.Path, "/svc-proxy.container"):
				proxy += p.Text
			case strings.HasSuffix(f.Path, "/Caddyfile.proxy"):
				caddyfile += p.Text
			}
		}
	}
	if strings.Contains(proxy, "spire") || strings.Contains(proxy, "SPIFFE_ENDPOINT_SOCKET") {
		t.Errorf("proxy reaches the Workload API without workloadidentity:\n%s", proxy)
	}
	if !strings.Contains(proxy, "Secret=svc-caddy-cloudflare,type=env,target=CLOUDFLARE_API_TOKEN\n") {
		t.Errorf("proxy lacks the token:\n%s", proxy)
	}
	if !strings.Contains(caddyfile, "tls admin@example.com {\n        dns cloudflare {env.CLOUDFLARE_API_TOKEN}\n") {
		t.Errorf("Caddyfile:\n%s", caddyfile)
	}
}

// sidecar is a facet adding a container with a volume.
type sidecar struct {
	Image string `json:"image"`
}

func (f *sidecar) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	p.Volume("side")
	p.Add(&pod.Container{Name: s.Name + "-side", Image: f.Image, Volume: []string{s.Name + "-side.volume:/data"}})
	return nil
}

func init() {
	modules.Register("service.sidecar", func() any { return new(sidecar) })
}

// TestFacet checks a service's facets: decoded from their fields, unknown
// fields rejected, adding to the pod, their volumes carried by restores, and
// a container name clash refused.
func TestFacet(t *testing.T) {
	var s Service
	if err := json.Unmarshal([]byte(`{"name": "svc", "uid": 2099, "sidecar": {"image": "x.io/s"}, "backup": {"restic": {"repository": "/srv/backups", "password": {"op": "op://v/i/p"}}}, "containers": {"app": {"image": "x.io/a"}}}`), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Facets) != 2 || s.Facets[1].(*sidecar).Image != "x.io/s" {
		t.Fatalf("facets = %+v", s.Facets)
	}
	if err := json.Unmarshal([]byte(`{"name": "svc", "sidecar": {"imag": "x.io/s"}}`), &s); err == nil || !strings.Contains(err.Error(), "imag") {
		t.Errorf("err = %v, want the facet's unknown field named", err)
	}
	if err := json.Unmarshal([]byte(`{"name": "svc", "sidecars2": {}}`), &s); err == nil || !strings.Contains(err.Error(), "sidecars2") {
		t.Errorf("err = %v, want the unknown field named", err)
	}

	s = Service{
		Name: "svc", UID: 2099,
		Facets:     []modules.Facet{&sidecar{Image: "x.io/s"}, &backup.Backup{Impl: &restic.Backup{Repository: nfs.Path{Dir: "/srv/backups"}, Password: modules.Secret{Op: "op://v/i/p"}}}},
		Containers: map[string]Container{"app": {Image: "x.io/a", Volumes: Volumes{{Key: "/data", Value: "data"}}}},
	}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		t.Fatal(err)
	}
	var restore string
	containers := map[string]bool{}
	for _, f := range b.Files {
		if f.Path == backup.RestoreUnitFile("svc") {
			restore = f.Parts[0].Text
		}
		containers[f.Path] = true
	}
	if !containers["/home/svc/.config/containers/systemd/svc-side.container"] {
		t.Error("no svc-side.container")
	}
	if !strings.Contains(restore, "svc-data") || !strings.Contains(restore, "svc-side") {
		t.Errorf("restore unit doesn't carry the volumes:\n%s", restore)
	}

	s.Containers["side"] = Container{Image: "x.io/t"}
	if err := renderService(t, &s); err == nil || !strings.Contains(err.Error(), "svc-side.container is added twice") {
		t.Errorf("err = %v, want the name clash refused", err)
	}
}

// TestBackupDecision checks a service's backup decision: without a backup
// facet it renders no backup, asks for no restic, and warns of its volumes,
// which a move leaves behind; backup: false silences the warning; a backup
// asks for restic and leaves nothing behind.
func TestBackupDecision(t *testing.T) {
	svc := func(facets ...modules.Facet) *Service {
		volumes := Volumes{{Key: "/data", Value: "data"}, {Key: "/cache", Value: "cache"}}
		return &Service{Name: "svc", UID: 2099, Facets: facets, Containers: map[string]Container{"app": {Image: "x.io/a", Volumes: volumes}}}
	}

	s := svc()
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	if err := s.Render(h, modules.NewBuilder(b, s.Name, map[string]string{})); err != nil {
		t.Fatal(err)
	}
	for _, f := range b.Files {
		if strings.Contains(f.Path, "restic") || strings.Contains(f.Path, "backup") || strings.Contains(f.Path, "restore") {
			t.Errorf("file %s without a backup", f.Path)
		}
	}
	if slices.Contains(b.Packages, "restic") || len(s.Needs().Modules) != 0 {
		t.Error("restic without a backup")
	}
	if got := unbacked(t, s, h); strings.Join(got, ",") != "data,cache" {
		t.Errorf("unbacked = %v, want data, cache", got)
	}
	if w := warnings(t, s, h); len(w) != 1 || !strings.Contains(w[0], "[data cache]") {
		t.Errorf("warnings = %v, want one naming data and cache", w)
	}

	s = svc(&backup.Backup{Declined: true})
	if w := warnings(t, s, h); len(w) != 0 {
		t.Errorf("backup: false: warnings = %v, want none", w)
	}
	if got := unbacked(t, s, h); len(got) != 2 {
		t.Errorf("backup: false: unbacked = %v, want both volumes", got)
	}
	if len(s.Needs().Modules) != 0 {
		t.Error("backup: false asks for restic")
	}

	s = svc(&backup.Backup{Impl: &restic.Backup{Repository: nfs.Path{Dir: "/srv/backups"}, Password: modules.Secret{Op: "op://v/i/f"}}})
	if u, w := unbacked(t, s, h), warnings(t, s, h); len(s.Needs().Modules) != 1 || len(u) != 0 || len(w) != 0 {
		t.Errorf("with a backup: needs %+v, unbacked %v, warnings %v", s.Needs(), u, w)
	}
}

// TestFileUnknownField checks that a field the code doesn't know is refused on
// a files entry and on one of its parts.
func TestFileUnknownField(t *testing.T) {
	for _, file := range []string{
		`{"text": "x", "mode": "0600"}`,
		`{"parts": [{"text": "x"}], "mode": "0600"}`,
		`{"parts": [{"text": "x", "mode": "0600"}]}`,
	} {
		var s Service
		err := json.Unmarshal([]byte(`{"name": "svc", "files": {"app.conf": `+file+`}}`), &s)
		if err == nil || !strings.Contains(err.Error(), `unknown field "mode"`) {
			t.Errorf("%s: err = %v, want the unknown field named", file, err)
		}
	}
}

// TestFacetVolumesAreUnbacked checks that the volumes a facet adds, such as
// tailscale's node state, count as the service's: a backup holds them, so a
// move without one must not leave them behind unremarked.
func TestFacetVolumesAreUnbacked(t *testing.T) {
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	svc := func(facets ...modules.Facet) *Service {
		ts := &mesh.Mesh{Port: 8080, Impl: &tailscale.Tailscale{AuthKey: modules.Secret{Op: "op://v/i/k"}, Image: "x.io/tailscale"}}
		return &Service{Name: "svc", UID: 2099, Facets: append(facets, ts), Containers: map[string]Container{"app": {Image: "x.io/a"}}}
	}
	if w := warnings(t, svc(), h); len(w) != 1 || !strings.Contains(w[0], "[tailscale]") {
		t.Errorf("warnings = %v, want one naming tailscale", w)
	}
	if got := unbacked(t, svc(&backup.Backup{Declined: true}), h); !slices.Equal(got, []string{"tailscale"}) {
		t.Errorf("backup: false: unbacked = %v, want tailscale", got)
	}
}

// TestExposedLocalhostIsWarnedOf checks the warning about mesh.tailscale,
// which opens every localhost port of the pod to the tailnet: once per
// service, naming all it reaches, whatever the backup decision, and not for
// a single app on a network of its own.
func TestExposedLocalhostIsWarnedOf(t *testing.T) {
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	const (
		pod  = "service svc: mesh.tailscale exposes every localhost port of the pod to the tailnet"
		fix  = "; limit the node to tcp:443 in your tailnet policy"
		host = "service svc: mesh.tailscale exposes every localhost port of the host to the tailnet"
	)
	proxy := func(h https.HTTPS) *https.HTTPS {
		h.Impl = &caddy.Caddy{Image: "x.io/caddy", ACME: caddy.ACME{Internal: &struct{}{}}}
		h.Port, h.Domains = 8080, []string{"svc.example"}
		return &h
	}
	auth := &https.Auth{Issuer: "https://id.example", ClientID: "id", ClientSecret: &modules.Secret{Op: "op://v/i/c"}}
	bearer := &https.Bearer{Issuer: "https://id.example", Resource: "https://svc.example", ClientIDs: []string{"id"}}
	calls := &mtls.MTLS{Impl: &ghostunnel.Ghostunnel{Image: "x.io/g"}, Calls: map[string]mtls.Call{
		"db": {LocalPort: 5432, Address: "db.example:8443", SPIFFEID: "spiffe://td/svc/db"}}}
	callers := &mtls.MTLS{Impl: &ghostunnel.Ghostunnel{Image: "x.io/g"}, Port: 8443, Target: 8080, Callers: map[string]mtls.Caller{
		"web": {ID: "spiffe://td/svc/web"}}}

	for _, tc := range []struct {
		name string
		edit func(*Service)
		want string
	}{
		{"one app", func(*Service) {}, ""},
		{"https without sign-in", func(s *Service) { s.Facets = append(s.Facets, proxy(https.HTTPS{})) }, ""},
		{"a oneshot container", func(s *Service) { s.Containers["init"] = Container{Image: "x.io/i", Oneshot: true} }, ""},
		{"mtls.calls", func(s *Service) { s.Facets = append(s.Facets, calls) }, pod + ", bypassing mtls" + fix},
		{"mtls.callers", func(s *Service) { s.Facets = append(s.Facets, callers) }, pod + ", bypassing mtls" + fix},
		{"https.auth", func(s *Service) { s.Facets = append(s.Facets, proxy(https.HTTPS{Auth: auth})) }, pod + ", bypassing https.auth" + fix},
		{"https.bearer", func(s *Service) { s.Facets = append(s.Facets, proxy(https.HTTPS{Bearer: bearer})) }, pod + ", bypassing https.bearer" + fix},
		{"several containers", func(s *Service) { s.Containers["db"] = Container{Image: "x.io/d"} }, pod + ", including those of containers [app db]" + fix},
		{"host network", func(s *Service) { s.Network, s.Net = "hostnet", Network{Host: &struct{}{}} }, host + fix},
		{"everything in a pod", func(s *Service) {
			s.Containers["db"] = Container{Image: "x.io/d"}
			s.Facets = append(s.Facets, calls, proxy(https.HTTPS{Auth: auth}))
		}, pod + ", including those of containers [app db], bypassing https.auth and mtls" + fix},
	} {
		for _, backedUp := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, backup decided %t", tc.name, backedUp), func(t *testing.T) {
				s := &Service{Name: "svc", UID: 2099, Network: "lan", Net: Network{Macvlan: &Macvlan{}},
					Containers: map[string]Container{"app": {Image: "x.io/a"}},
					Facets:     []modules.Facet{&mesh.Mesh{Port: 8080, Impl: &tailscale.Tailscale{AuthKey: modules.Secret{Op: "op://v/i/k"}, Image: "x.io/tailscale"}}}}
				identity(s)
				if tc.name == "one app" {
					s.Network, s.Net = "", Network{}
				}
				tc.edit(s)
				if backedUp {
					s.Facets = append(s.Facets, &backup.Backup{Declined: true})
				}
				got := warnings(t, s, h)
				if !backedUp {
					// The volume warning comes first, and stays.
					if len(got) == 0 || !strings.Contains(got[0], "no backup holds volumes") {
						t.Fatalf("warnings = %q, want the volumes' first", got)
					}
					got = got[1:]
				}
				var want []string
				if tc.want != "" {
					want = []string{tc.want}
				}
				if !slices.Equal(got, want) {
					t.Errorf("warnings = %q, want %q", got, want)
				}
				if err := renderService(t, s); err != nil {
					t.Errorf("refused: %v", err)
				}
			})
		}
	}

	// Without a mesh, nothing exposes localhost.
	s := &Service{Name: "svc", UID: 2099, Containers: map[string]Container{"app": {Image: "x.io/a"}, "db": {Image: "x.io/d"}}}
	if w := warnings(t, s, h); len(w) != 0 {
		t.Errorf("without a mesh: warnings = %q, want none", w)
	}
}

func unbacked(t *testing.T, s *Service, h modules.Host) []string {
	t.Helper()
	v, err := s.Unbacked(h)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func warnings(t *testing.T, s *Service, h modules.Host) []string {
	t.Helper()
	w, err := s.Warnings(h)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// TestNASShares checks volumes and a repository on the lab's NAS: the
// service asks its host for the shares they use, and the container mounts
// the share's directory.
func TestNASShares(t *testing.T) {
	var s Service
	err := json.Unmarshal([]byte(`{
		"name": "svc", "uid": 2099,
		"backup": {"restic": {"repository": {"nfs": {"share": "backups", "path": "services"}}, "password": {"op": "op://v/i/p"}}},
		"containers": {"app": {"image": "x.io/a", "relabel": true, "volumes": {
			"/data": {"nfs": {"share": "family", "path": "Media", "ro": true}},
			"/config": "config"
		}}}
	}`), &s)
	if err != nil {
		t.Fatal(err)
	}
	n := s.Needs()
	if !slices.Equal(n.Shares, []string{"backups", "family"}) {
		t.Errorf("shares = %v, want backups and family", n.Shares)
	}
	// The pod never mounts the repository's share.
	if want := []modules.SharePod{{Share: "family", Service: "svc"}}; !slices.Equal(n.Pods, want) {
		t.Errorf("pods = %v, want %v", n.Pods, want)
	}

	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	if err := s.Render(h, modules.NewBuilder(b, s.Name, map[string]string{})); err != nil {
		t.Fatal(err)
	}
	var app, env string
	for _, f := range b.Files {
		switch f.Path {
		case "/home/svc/.config/containers/systemd/svc-app.container":
			app = f.Parts[0].Text
		case "/etc/restic-svc.env":
			env = f.Parts[0].Text
		}
	}
	if !strings.Contains(app, "Volume=/mnt/nas/family/Media:/data:ro,z\n") {
		t.Errorf("app doesn't mount the share:\n%s", app)
	}
	if !strings.Contains(env, "RESTIC_REPOSITORY=/mnt/nas/backups/services/svc\n") {
		t.Errorf("repository isn't on the share:\n%s", env)
	}
}
