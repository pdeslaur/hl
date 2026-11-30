package service

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/modules/edge/cloudflared"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/https/caddy"
	"github.com/pdeslaur/hl/pod"
)

// stsACME answers DNS-01 challenges through cloudflare-sts.
var stsACME = caddy.ACME{DNS: &caddy.ACMEDNS{CloudflareSTS: &struct{}{}}}

func renderService(t *testing.T, s *Service) error {
	t.Helper()
	b := &bundle.Bundle{}
	h := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}, Link: "eth0"}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := s.Render(h, mb); err != nil {
		return err
	}
	return mb.Err()
}

// derive adds a derived secret, and what derived secrets need, to s.
func derive(s *Service, name string, secret PodmanSecret) {
	s.Secrets = map[string]PodmanSecret{name: secret}
	s.Spiffe = &Spiffe{}
	s.Keybroker = &Keybroker{URL: "https://broker:8443", SPIFFEID: "spiffe://td/svc/broker"}
}

// cloudflareSTS adds what the sidecars acting through cloudflare-sts need to
// s.
func cloudflareSTS(s *Service) {
	s.Spiffe = &Spiffe{}
	s.CloudflareSTS = &CloudflareSTS{URL: "https://cloudflare-sts.example", SPIFFEID: "spiffe://td/svc/svc"}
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
		name: "workload API without spiffe",
		edit: func(s *Service) {
			s.Spiffe = nil
			s.Containers["app"] = Container{Image: "x.io/a", WorkloadAPI: true}
		},
		want: "uses the Workload API, but svc sets no spiffe",
	}, {
		name: "JWT-SVID without spiffe",
		edit: func(s *Service) {
			s.Spiffe = nil
			s.Containers["app"] = Container{Image: "x.io/a", JWTSVID: &JWTSVID{Audience: "aud", Path: "/run/token"}}
		},
		want: "sets jwtSVID, but svc sets no spiffe",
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
		name: "https without spiffe",
		edit: func(s *Service) {
			s.Spiffe = nil
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 80, Domains: []string{"svc.example"}})
		},
		want: "sets no spiffe, which its https",
	}, {
		name: "https without cloudflareSTS",
		edit: func(s *Service) {
			s.CloudflareSTS = nil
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
		name: "mtls without callers",
		edit: func(s *Service) { s.MTLS = &MTLS{Port: 9443, Target: 8080} },
		want: "allows no callers",
	}, {
		name: "mtls to itself",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 9443, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a"}}}
		},
		want: "forwards port 9443 to itself",
	}, {
		name: "mtls on the app's port",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Port: 8080, Target: 9000, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a"}}}
		},
		want: "mtls.port is port 8080, which https.port uses",
	}, {
		name: "call on mtls port",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a"}}}
			s.Calls = map[string]Call{"b": {LocalPort: 9443, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}}
		},
		want: "calls.b.localPort is port 9443, which mtls.port uses",
	}, {
		name: "call on the app's port",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a"}}}
			s.Calls = map[string]Call{"b": {LocalPort: 8080, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}}
		},
		want: "calls.b.localPort is port 8080, which mtls.target uses",
	}, {
		name: "get without https",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}}}}
		},
		want: "mtls.callers.g sets get, which needs https",
	}, {
		name: "get without a port",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Get: []string{"/ping"}}}}
		},
		want: "mtls.callers.g sets get without a port",
	}, {
		name: "port without get",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", Port: 9444}}}
		},
		want: "mtls.callers.a sets a port without get or requests",
	}, {
		name: "target without get",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", Target: 8081}}}
		},
		want: "mtls.callers.a sets a target without get or requests",
	}, {
		name: "requests without https",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/host/r/up", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}}}}
		},
		want: "mtls.callers.r sets requests, which needs https",
	}, {
		name: "requests without a port",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/host/r/up", Requests: []Request{{Method: "POST", Path: "/up/*"}}}}}
		},
		want: "mtls.callers.r sets requests without a port",
	}, {
		name: "get and requests",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/svc/r", Port: 9444, Get: []string{"/ping"}, Requests: []Request{{Method: "POST", Path: "/up/*"}}}}}
		},
		want: "mtls.callers.r sets both get and requests",
	}, {
		name: "query without requests",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}, Query: map[string]string{"a": "b"}}}}
		},
		want: "mtls.callers.g sets query or dropHeaders without requests",
	}, {
		name: "dropHeaders on a full caller",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", DropHeaders: []string{"X-*"}}}}
		},
		want: "mtls.callers.a sets query or dropHeaders without requests",
	}, {
		name: "full callers without a port",
		edit: func(s *Service) {
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a"}}}
		},
		want: "mtls.port is unset",
	}, {
		name: "port without full callers",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}}}}
		},
		want: "mtls.port is set, but every caller sets get or requests",
	}, {
		name: "get on the mtls port",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{
				"a": {ID: "spiffe://td/svc/a"},
				"g": {ID: "spiffe://td/svc/g", Port: 9443, Get: []string{"/ping"}},
			}}
		},
		want: "mtls.callers.g.port is port 9443, which mtls.port uses",
	}, {
		name: "app on the get listener",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 2020, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 2020, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}}}}
		},
		want: "is port 2020, which https.port uses",
	}, {
		name: "call to a limited caller",
		edit: func(s *Service) {
			s.Facets = append(s.Facets, &https.HTTPS{Impl: &caddy.Caddy{ACME: stsACME}, Port: 8080, Domains: []string{"svc.example"}})
			s.MTLS = &MTLS{Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}}}}
			s.Calls = map[string]Call{"g": {LocalPort: 19000, Address: "g:9443", SPIFFEID: "spiffe://td/svc/g"}}
		},
		want: "both sidecars would be mtls-g",
	}, {
		name: "container named as a sidecar",
		edit: func(s *Service) {
			s.Containers["mtls-b"] = Container{Image: "x.io/a"}
			s.Calls = map[string]Call{"b": {LocalPort: 19000, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}}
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
		name: "container named as the SMTP relay",
		edit: func(s *Service) {
			s.Containers["smtp"] = Container{Image: "x.io/a"}
			cloudflareSTS(s)
			s.SMTP = &struct{}{}
		},
		want: "container smtp has the name of the SMTP relay",
	}, {
		name: "smtp without cloudflareSTS",
		edit: func(s *Service) {
			s.CloudflareSTS = nil
			s.SMTP = &struct{}{}
		},
		want: "sets no cloudflareSTS",
	}, {
		name: "tunnel id without spiffe",
		edit: func(s *Service) {
			cloudflareSTS(s)
			s.Spiffe = nil
			s.Facets = append(s.Facets, &edge.Edge{Domains: []string{"svc.example"}, Impl: &cloudflared.Cloudflared{ID: "00000000-0000-4000-8000-000000000001", Port: 8080}})
		},
		want: "sets no spiffe",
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
		name: "derived secret beside a 1Password field",
		edit: func(s *Service) {
			derive(s, "URL", PodmanSecret{Parts: []SecretPart{{Op: "Svc/USER"}, {Derive: &Derive{Name: "PASSWORD"}}}})
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"URL,type=env"}}
		},
		want: "joins a derived secret with the secret Svc/USER",
	}, {
		name: "derived secret in a file",
		edit: func(s *Service) {
			s.Files = map[string]File{"config": {Parts: []SecretPart{{Derive: &Derive{Name: "KEY"}}}}}
		},
		want: "only containers read derived secrets",
	}, {
		name: "derived secret without keybroker",
		edit: func(s *Service) {
			derive(s, "KEY", PodmanSecret{Derive: &Derive{Name: "KEY"}})
			s.Keybroker = nil
			s.Containers["app"] = Container{Image: "x.io/a", Secrets: []string{"KEY,type=env"}}
		},
		want: "derived secrets need keybroker",
	}, {
		name: "credential for a missing container",
		edit: func(s *Service) {
			s.Credentials = map[string]Credential{"master": {Container: "broker", Path: "/master"}}
		},
		want: "credential master: no container broker",
	}, {
		name: "credential for a named user",
		edit: func(s *Service) {
			s.Containers["app"] = Container{Image: "x.io/a", User: "app", Group: "10001"}
			s.Credentials = map[string]Credential{"master": {Container: "app", Path: "/master"}}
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
		edit: func(s *Service) { s.MTLS = &MTLS{} },
		want: "mtls needs a macvlan network",
	}, {
		name: "credentials on the default network",
		edit: func(s *Service) { s.Credentials = map[string]Credential{"key": {Container: "app", Path: "/key"}} },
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

// TestHTTPSWithoutSpiffe checks that a service answering challenges with a
// Cloudflare token needs no SPIFFE: Caddy gets the token as a podman secret
// and no Workload API.
func TestHTTPSWithoutSpiffe(t *testing.T) {
	s := &Service{
		Name: "svc", UID: 2099,
		Network:    "lan",
		Net:        Network{Macvlan: &Macvlan{}},
		Facets:     []modules.Facet{&https.HTTPS{Port: 8080, Domains: []string{"svc.example"}, HTTP3: true, Impl: &caddy.Caddy{Image: "x.io/caddy", ACME: caddy.ACME{Email: "admin@example.com", DNS: &caddy.ACMEDNS{Cloudflare: &caddy.Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}}}}},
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
		t.Errorf("proxy reaches the Workload API without spiffe:\n%s", proxy)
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
		Facets:     []modules.Facet{&sidecar{Image: "x.io/s"}, &backup.Backup{Impl: &restic.Backup{Repository: "/srv/backups", Password: modules.Secret{Op: "op://v/i/p"}}}},
		Containers: map[string]Container{"app": {Image: "x.io/a", Volumes: Ordered{{Key: "/data", Value: "data"}}}},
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
		volumes := Ordered{{Key: "/data", Value: "data"}, {Key: "/cache", Value: "cache"}}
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
	if got := s.Unbacked(); strings.Join(got, ",") != "data,cache" {
		t.Errorf("unbacked = %v, want data, cache", got)
	}
	if w := s.Warnings(); len(w) != 1 || !strings.Contains(w[0], "[data cache]") {
		t.Errorf("warnings = %v, want one naming data and cache", w)
	}

	s = svc(&backup.Backup{Declined: true})
	if w := s.Warnings(); len(w) != 0 {
		t.Errorf("backup: false: warnings = %v, want none", w)
	}
	if got := s.Unbacked(); len(got) != 2 {
		t.Errorf("backup: false: unbacked = %v, want both volumes", got)
	}
	if len(s.Needs().Modules) != 0 {
		t.Error("backup: false asks for restic")
	}

	s = svc(&backup.Backup{Impl: &restic.Backup{Repository: "/srv/backups", Password: modules.Secret{Op: "op://v/i/f"}}})
	if len(s.Needs().Modules) != 1 || len(s.Unbacked()) != 0 || len(s.Warnings()) != 0 {
		t.Errorf("with a backup: needs %+v, unbacked %v, warnings %v", s.Needs(), s.Unbacked(), s.Warnings())
	}
}
