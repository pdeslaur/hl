// Package tailscale serves services on a tailnet.
package tailscale

import (
	"encoding/json"
	"fmt"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.tailnet", func() any { return new(Tailnet) })
}

// Tailnet mirrors #Tailnet, a service's tailnet field.
type Tailnet struct {
	Port    int            `json:"port"`
	AuthKey modules.Secret `json:"authKey"`
	Image   string         `json:"image"`
}

// Extend adds the tailscale sidecar serving the service on the tailnet, its
// volume holding the node, and the serve config proxying HTTPS to the
// service's port. containerboot fills in ${TS_CERT_DOMAIN}, the node's name
// on the tailnet.
func (t *Tailnet) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	name := s.Name + "-tailscale"
	key := name + "-authkey"
	b.Secret(bundle.PodmanSecret{User: s.Name, Name: key, Unit: s.Pod, Parts: []bundle.Part{{Secret: t.AuthKey.Bundle()}}})
	serve, err := json.MarshalIndent(map[string]any{
		"TCP": map[string]any{"443": map[string]bool{"HTTPS": true}},
		"Web": map[string]any{"${TS_CERT_DOMAIN}:443": map[string]any{
			"Handlers": map[string]any{"/": map[string]string{"Proxy": fmt.Sprintf("http://127.0.0.1:%d", t.Port)}},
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
