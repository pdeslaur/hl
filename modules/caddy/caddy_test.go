package caddy

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func service() modules.Service {
	return modules.Service{Name: "svc", Owner: "svc:svc", Config: "/home/svc/.config", Pod: "svc-pod.service", NetNS: "/run/user/2099/netns/svc"}
}

func extend(t *testing.T, h *HTTPS, s modules.Service) (*bundle.Bundle, *pod.Pod, error) {
	t.Helper()
	b := &bundle.Bundle{}
	p := &pod.Pod{Name: s.Name}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := h.Extend(s, p, mb); err != nil {
		return nil, nil, err
	}
	return b, p, mb.Err()
}

// TestExtend checks the Caddy sidecar: its Caddyfile, with the send timeout
// and a limited caller, its volume, its token as a podman secret, and a
// token tunnel's sidecar.
func TestExtend(t *testing.T) {
	h := &HTTPS{
		Port: 8080, Domains: []string{"svc.example"}, HTTP3: true, Image: "x.io/caddy",
		Timeouts: Timeouts{Send: "5m"},
		ACME:     ACME{DNS: &ACMEDNS{Cloudflare: &Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}},
		Tunnel:   &Tunnel{Token: &modules.Secret{Env: "TUNNEL"}, Image: "x.io/cloudflared"},
	}
	s := service()
	s.Limited = []modules.Limited{{Caller: "web", Listen: 2020, Target: 8080, Requests: []modules.Request{{Method: "POST", Path: "/hook"}}}}
	b, p, err := extend(t, h, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 1 || b.Files[0].Path != "/home/svc/.config/Caddyfile.proxy" || b.Files[0].Unit != "svc-proxy.service" {
		t.Fatalf("files = %+v", b.Files)
	}
	caddyfile := b.Files[0].Parts[0].Text
	for _, want := range []string{"write_idle 5m", "trusted_proxies static 127.0.0.1/32", "http://:2020 {", "method('POST') && path('/hook')"} {
		if !strings.Contains(caddyfile, want) {
			t.Errorf("Caddyfile lacks %q:\n%s", want, caddyfile)
		}
	}
	var names []string
	for _, sec := range b.Secrets {
		names = append(names, sec.Name)
	}
	if strings.Join(names, " ") != "svc-caddy-cloudflare svc-tunnel-token" {
		t.Errorf("secrets = %v", names)
	}
	if v := p.Volumes(); len(v) != 1 || v[0] != "caddy" {
		t.Errorf("volumes = %v", v)
	}
	if c := p.Container("svc-proxy"); c == nil || c.Image != "x.io/caddy" {
		t.Errorf("proxy = %+v", c)
	}
	if c := p.Container("svc-cloudflared"); c == nil || c.Image != "x.io/cloudflared" {
		t.Errorf("cloudflared = %+v", c)
	}
	if got := h.Ports(); got[443] == "" || got[8080] != "https.port" {
		t.Errorf("ports = %v", got)
	}
}

// TestExtendRefuses checks what https needs: a macvlan network, and spiffe
// and cloudflareSTS to act through cloudflare-sts.
func TestExtendRefuses(t *testing.T) {
	sts := ACME{DNS: &ACMEDNS{CloudflareSTS: &struct{}{}}}
	for _, tc := range []struct {
		name string
		s    func() modules.Service
		want string
	}{
		{"no macvlan", func() modules.Service { s := service(); s.NetNS = ""; return s }, "needs a macvlan network"},
		{"no broker", service, "sets no cloudflareSTS"},
		{"no spiffe", func() modules.Service {
			s := service()
			s.CloudflareSTS = &modules.CloudflareSTS{URL: "https://sts", SPIFFEID: "spiffe://td/svc/sts"}
			return s
		}, "sets no spiffe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := extend(t, &HTTPS{Port: 8080, Domains: []string{"svc.example"}, ACME: sts}, tc.s())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
