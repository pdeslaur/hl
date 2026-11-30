// Package tailscale serves services on a tailnet: an implementation of the
// mesh concept, mesh.tailscale.
package tailscale

import (
	"encoding/json"
	"fmt"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/mesh"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("mesh.tailscale", func() any { return new(Tailscale) })
}

// Tailscale mirrors #Tailscale, a service's mesh.tailscale.
type Tailscale struct {
	AuthKey modules.Secret `json:"authKey"`
	Image   string         `json:"image"`
}

// Extend adds the tailscale sidecar serving the service on the tailnet, its
// volume holding the node, and the serve config proxying HTTPS to the
// mesh's port. containerboot fills in ${TS_CERT_DOMAIN}, the node's name
// on the tailnet.
func (t *Tailscale) Extend(s modules.Service, m *mesh.Mesh, p *pod.Pod, b *modules.Builder) error {
	name := s.Name + "-tailscale"
	key := name + "-authkey"
	b.Secret(bundle.PodmanSecret{User: s.Name, Name: key, Unit: s.Pod, Parts: []bundle.Part{{Secret: t.AuthKey.Bundle()}}})
	serve, err := json.MarshalIndent(map[string]any{
		"TCP": map[string]any{"443": map[string]bool{"HTTPS": true}},
		"Web": map[string]any{"${TS_CERT_DOMAIN}:443": map[string]any{
			"Handlers": map[string]any{"/": map[string]string{"Proxy": fmt.Sprintf("http://127.0.0.1:%d", m.Port)}},
		}},
	}, "", "  ")
	if err != nil {
		return err
	}
	config := s.Config + "/tailscale-serve.json"
	b.File(bundle.File{Path: config, Owner: s.Owner, Mode: 0o644, Unit: name + ".service", Parts: []bundle.Part{bundle.Text(string(serve) + "\n")}})
	p.Volume("tailscale")
	p.Add(&pod.Container{
		Image:          t.Image,
		AutoUpdate:     "registry",
		Name:           name,
		DropCapability: []string{"ALL"},
		Environment: []string{
			"TS_HOSTNAME=" + s.Name,
			"TS_STATE_DIR=/var/lib/tailscale",
			"TS_USERSPACE=true",
			"TS_AUTH_ONCE=true",
			"TS_SERVE_CONFIG=/config/serve.json",
		},
		NoNewPrivileges: true,
		Secret:          []string{key + ",type=env,target=TS_AUTHKEY"},
		Volume: []string{
			name + ".volume:/var/lib/tailscale:z",
			config + ":/config/serve.json:ro,z",
		},
	})
	return nil
}
