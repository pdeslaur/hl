// Package tailscale serves services on a tailnet: an implementation of the
// mesh concept, mesh.tailscale.
package tailscale

import (
	"encoding/json"
	"fmt"

	"github.com/pdeslaur/hl/bundle"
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

// LocalhostExposure says that the tailnet reaches all of localhost: in
// userspace, tailscaled forwards a connection to any port that tailscale
// serve doesn't handle to the same port on 127.0.0.1, which the sidecar
// shares with the pod.
func (t *Tailscale) LocalhostExposure() modules.LocalhostExposure {
	return modules.LocalhostExposure{
		By:  "mesh.tailscale",
		To:  "the tailnet",
		Fix: "limit the node to tcp:443 in your tailnet policy",
	}
}

// Extend adds the tailscale sidecar serving the service on the tailnet, its
// volume holding the node, and the serve config proxying HTTPS to the
// mesh's port. containerboot fills in ${TS_CERT_DOMAIN}, the node's name
// on the tailnet.
func (t *Tailscale) Extend(s modules.Service, m *mesh.Mesh, p *pod.Pod, b *modules.Builder) error {
	name := s.Name + "-tailscale"
	key := name + "-authkey"
	b.Secret(s.PodmanSecret(key, bundle.Part{Secret: t.AuthKey.Bundle()}))
	serve, err := json.MarshalIndent(map[string]any{
		"TCP": map[string]any{"443": map[string]bool{"HTTPS": true}},
		"Web": map[string]any{"${TS_CERT_DOMAIN}:443": map[string]any{
			"Handlers": map[string]any{"/": map[string]string{"Proxy": fmt.Sprintf("http://127.0.0.1:%d", m.Port)}},
		}},
	}, "", "  ")
	if err != nil {
		return err
	}
	f := s.ConfigFile("tailscale-serve.json", name+".service", bundle.Text(string(serve)+"\n"))
	b.File(f)
	config := f.Path
	const volume = "tailscale"
	p.Volume(volume)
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
			// containerboot passes this to tailscale up as an argument, which
			// every local user can read, so it names the file holding the key.
			"TS_AUTHKEY=file:/run/secrets/" + key,
			"TS_SERVE_CONFIG=/config/serve.json",
		},
		NoNewPrivileges: true,
		Secret:          []string{key},
		Volume: []string{
			pod.VolumeUnit(s.Name, volume) + ":/var/lib/tailscale:z",
			config + ":/config/serve.json:ro,z",
		},
	})
	return nil
}
