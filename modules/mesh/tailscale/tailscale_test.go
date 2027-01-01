package tailscale

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/mesh"
	"github.com/pdeslaur/hl/pod"
)

// TestExtend checks the tailscale sidecar: its auth key as a podman secret
// mounted as a file, its node in a volume of the pod, and the serve config
// proxying to the mesh's port.
func TestExtend(t *testing.T) {
	m := &mesh.Mesh{Port: 8080, Impl: &Tailscale{AuthKey: modules.Secret{Env: "TS_KEY"}, Image: "docker.io/tailscale/tailscale:stable"}}
	s := modules.Service{Name: "svc", Owner: "svc:svc", Config: "/home/svc/.config", Pod: "svc-pod.service"}
	p := &pod.Pod{Name: "svc"}
	b := &bundle.Bundle{}
	mb := modules.NewBuilder(b, "svc", map[string]string{})
	if err := m.Extend(s, p, mb); err != nil {
		t.Fatal(err)
	}
	if err := mb.Err(); err != nil {
		t.Fatal(err)
	}

	if len(b.Files) != 1 || b.Files[0].Path != "/home/svc/.config/tailscale-serve.json" || b.Files[0].Unit != "svc-tailscale.service" {
		t.Fatalf("files = %+v", b.Files)
	}
	if serve := b.Files[0].Parts[0].Text; !strings.Contains(serve, `"Proxy": "http://127.0.0.1:8080"`) || !strings.Contains(serve, "${TS_CERT_DOMAIN}:443") {
		t.Errorf("serve config:\n%s", serve)
	}
	if len(b.Secrets) != 1 {
		t.Fatalf("secrets = %+v", b.Secrets)
	}
	if s := b.Secrets[0]; s.Name != "svc-tailscale-authkey" || s.Unit != "svc-pod.service" || s.Parts[0].Secret == nil || s.Parts[0].Secret.Provider != "env" || s.Parts[0].Secret.Ref != "TS_KEY" {
		t.Errorf("auth key secret = %+v", s)
	}
	if v := p.Volumes(); len(v) != 1 || v[0] != "tailscale" {
		t.Errorf("volumes = %v", v)
	}
	quadlets, err := p.Render()
	if err != nil {
		t.Fatal(err)
	}
	var c string
	for _, q := range quadlets {
		if q.File == "svc-tailscale.container" {
			c = q.Text
		}
	}
	for _, want := range []string{
		"Image=docker.io/tailscale/tailscale:stable\n",
		"Secret=svc-tailscale-authkey\n",
		"Environment=TS_AUTHKEY=file:/run/secrets/svc-tailscale-authkey\n",
		"Environment=TS_AUTH_ONCE=true\n",
		"Volume=svc-tailscale.volume:/var/lib/tailscale:z\n",
		"Volume=/home/svc/.config/tailscale-serve.json:/config/serve.json:ro,z\n",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("sidecar lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "type=env") {
		t.Errorf("sidecar has a secret in its environment:\n%s", c)
	}
}
