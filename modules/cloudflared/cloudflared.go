// Package cloudflared connects services to Cloudflare tunnels: the tunnel
// facet.
package cloudflared

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/spire"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.tunnel", func() any { return new(Tunnel) })
}

// Tunnel mirrors #Tunnel, a service's tunnel field: a token or an id.
type Tunnel struct {
	Token   *modules.Secret `json:"token,omitempty"`
	ID      string          `json:"id,omitempty"`
	Domains []string        `json:"domains"`
	Port    int             `json:"port,omitempty"`
	Image   string          `json:"image"`
}

// ClientIPHeader is where Cloudflare's edge passes on the client's address,
// for a proxy behind the tunnel.
func (t *Tunnel) ClientIPHeader() string { return "Cf-Connecting-Ip" }

// Extend adds the cloudflared sidecar connecting the pod to the tunnel. A
// token tunnel's hostnames, and where they point in the pod, are configured
// in Cloudflare. A locally-managed tunnel's credentials come from
// cloudflare-sts at each start, and its ingress sends each domain to the
// service's proxy, which serves it with its certificate, or without one, to
// port.
func (t *Tunnel) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	name := s.Name + "-cloudflared"
	if t.Token != nil {
		token := s.Name + "-tunnel-token"
		b.Secret(bundle.PodmanSecret{User: s.Name, Name: token, Unit: s.Pod, Parts: []bundle.Part{{Secret: t.Token.Bundle()}}})
		p.Add(&pod.Container{
			Image:           t.Image,
			AutoUpdate:      "registry",
			Name:            name,
			DropCapability:  []string{"ALL"},
			Exec:            "tunnel --no-autoupdate run",
			Group:           "10001",
			NoNewPrivileges: true,
			Secret:          []string{token + ",type=env,target=TUNNEL_TOKEN"},
			User:            "10001",
		})
		return nil
	}
	sts, err := s.Broker()
	if err != nil {
		return err
	}
	text, err := t.config(s)
	if err != nil {
		return err
	}
	config := s.Config + "/cloudflared.yml"
	b.File(bundle.File{Path: config, Owner: s.Owner, Mode: 0o644, Unit: name + ".service", Parts: []bundle.Part{bundle.Text(text)}})
	// The credentials live on a tmpfs of the container's own, owned by its
	// user.
	spec := spire.BrokerSidecar(s.Name, "cloudflared", t.Image, sts.URL, sts.SPIFFEID+":tunnel")
	spec.Environment = append(spec.Environment,
		"CREDENTIALS_FILE=/run/cloudflared/credentials.json",
		"CLOUDFLARED_CONFIG=/etc/cloudflared/config.yml")
	spec.Mount = []string{"type=tmpfs,destination=/run/cloudflared,tmpfs-mode=0700,U=true"}
	spec.Volume = append(spec.Volume, config+":/etc/cloudflared/config.yml:ro,z")
	p.Add(spec)
	return nil
}

// config returns a locally-managed tunnel's cloudflared config: each domain
// to the proxy, which serves it with its certificate, or to port without
// one, and a 404 for anything else.
func (t *Tunnel) config(s modules.Service) (string, error) {
	type originRequest struct {
		OriginServerName string `json:"originServerName"`
	}
	type rule struct {
		Hostname      string         `json:"hostname,omitempty"`
		Service       string         `json:"service"`
		OriginRequest *originRequest `json:"originRequest,omitempty"`
	}
	var ingress []rule
	if proxy, ok := modules.Find[modules.Proxy](s.Facets); ok {
		if t.Port != 0 {
			return "", fmt.Errorf("tunnel.port is set, but the tunnel goes through https")
		}
		domains := t.Domains
		if len(domains) == 0 {
			domains = proxy.Hostnames()
		}
		for _, d := range domains {
			ingress = append(ingress, rule{Hostname: d, Service: "https://localhost:443", OriginRequest: &originRequest{d}})
		}
	} else {
		if len(t.Domains) == 0 || t.Port == 0 {
			return "", fmt.Errorf("tunnel sets an id without https, so it needs domains and a port")
		}
		for _, d := range t.Domains {
			ingress = append(ingress, rule{Hostname: d, Service: "http://localhost:" + strconv.Itoa(t.Port)})
		}
	}
	ingress = append(ingress, rule{Service: "http_status:404"})
	b, err := json.MarshalIndent(map[string]any{"ingress": ingress}, "", "  ")
	if err != nil {
		return "", err
	}
	// YAML is a superset of JSON.
	return string(b) + "\n", nil
}
