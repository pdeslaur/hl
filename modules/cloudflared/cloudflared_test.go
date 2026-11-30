package cloudflared

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

// proxy is a facet serving the service over HTTPS.
type proxy struct{}

func (proxy) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
func (proxy) Ports() map[int]string                                    { return nil }
func (proxy) Hostnames() []string                                      { return []string{"svc.example"} }

func service(facets ...modules.Facet) modules.Service {
	return modules.Service{
		Name: "svc", Owner: "svc:svc", Config: "/home/svc/.config", Pod: "svc-pod.service",
		Spiffe: true, CloudflareSTS: &modules.CloudflareSTS{URL: "https://sts.example", SPIFFEID: "spiffe://td/svc/svc"},
		Facets: facets,
	}
}

func extend(t *testing.T, tn *Tunnel, s modules.Service) (*bundle.Bundle, *pod.Pod, error) {
	t.Helper()
	b := &bundle.Bundle{}
	p := &pod.Pod{Name: "svc"}
	mb := modules.NewBuilder(b, "svc", map[string]string{})
	if err := tn.Extend(s, p, mb); err != nil {
		return nil, nil, err
	}
	return b, p, mb.Err()
}

// TestToken checks a token tunnel: its token as a podman secret and the
// sidecar running it.
func TestToken(t *testing.T) {
	b, p, err := extend(t, &Tunnel{Token: &modules.Secret{Env: "TUNNEL"}, Image: "x.io/cloudflared"}, service())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Secrets) != 1 || b.Secrets[0].Name != "svc-tunnel-token" {
		t.Errorf("secrets = %+v", b.Secrets)
	}
	if c := p.Container("svc-cloudflared"); c == nil || c.Exec != "tunnel --no-autoupdate run" {
		t.Errorf("sidecar = %+v", c)
	}
}

// TestIngress checks a locally-managed tunnel's ingress: through the proxy,
// its domains by default, or without one, to the port.
func TestIngress(t *testing.T) {
	config := func(b *bundle.Bundle) string {
		for _, f := range b.Files {
			if f.Path == "/home/svc/.config/cloudflared.yml" {
				return f.Parts[0].Text
			}
		}
		t.Fatal("no cloudflared.yml")
		return ""
	}
	b, p, err := extend(t, &Tunnel{ID: "x", Image: "x.io/svid"}, service(proxy{}))
	if err != nil {
		t.Fatal(err)
	}
	if c := config(b); !strings.Contains(c, `"hostname": "svc.example"`) || !strings.Contains(c, `"service": "https://localhost:443"`) {
		t.Errorf("through the proxy:\n%s", c)
	}
	if c := p.Container("svc-cloudflared"); c == nil || !slices.Contains(c.Environment, "PROFILE=spiffe://td/svc/svc:tunnel") {
		t.Errorf("sidecar = %+v", c)
	}

	b, _, err = extend(t, &Tunnel{ID: "x", Domains: []string{"app.example"}, Port: 8080}, service())
	if err != nil {
		t.Fatal(err)
	}
	if c := config(b); !strings.Contains(c, `"hostname": "app.example"`) || !strings.Contains(c, `"service": "http://localhost:8080"`) {
		t.Errorf("without a proxy:\n%s", c)
	}

	for _, tc := range []struct {
		name string
		tn   *Tunnel
		s    modules.Service
		want string
	}{
		{"no port without a proxy", &Tunnel{ID: "x", Domains: []string{"app.example"}}, service(), "needs domains and a port"},
		{"port with a proxy", &Tunnel{ID: "x", Port: 8080}, service(proxy{}), "goes through https"},
		{"no spiffe", &Tunnel{ID: "x", Domains: []string{"app.example"}, Port: 8080}, modules.Service{Name: "svc", CloudflareSTS: &modules.CloudflareSTS{}}, "sets no spiffe"},
	} {
		if _, _, err := extend(t, tc.tn, tc.s); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}
