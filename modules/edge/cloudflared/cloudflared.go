// Package cloudflared connects services to Cloudflare tunnels: an
// implementation of the edge concept, edge.cloudflared.
package cloudflared

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("edge.cloudflared", func() any { return new(Cloudflared) })
}

// Cloudflared mirrors #Cloudflared, a service's edge.cloudflared: a token
// or an id.
type Cloudflared struct {
	Token *modules.Secret `json:"token,omitempty"`
	ID    string          `json:"id,omitempty"`
	Port  int             `json:"port,omitempty"`
	Image string          `json:"image"`
}

// ClientIPHeader is where Cloudflare's edge passes on the client's address,
// for a proxy behind the tunnel.
func (t *Cloudflared) ClientIPHeader() string { return "Cf-Connecting-Ip" }

// Extend adds the cloudflared sidecar connecting the pod to the tunnel,
// which carries HTTP alone. A token tunnel's hostnames, and where they point
// in the pod, are configured in Cloudflare. A locally-managed tunnel's
// credentials come from cloudflare-sts at each start, and its ingress sends
// each of the edge's domains to the service's proxy, which serves it with
// its certificate, or without one, to port.
func (t *Cloudflared) Extend(s modules.Service, e *edge.Edge, p *pod.Pod, b *modules.Builder) error {
	if len(e.Ports) > 0 {
		return fmt.Errorf("edge.cloudflared carries HTTP alone, not edge.ports")
	}
	name := s.Name + "-cloudflared"
	if t.Token != nil {
		if len(e.Domains) > 0 {
			return fmt.Errorf("edge.domains are configured in Cloudflare for a tunnel with a token")
		}
		token := s.Name + "-tunnel-token"
		b.Secret(s.PodmanSecret(token, bundle.Part{Secret: t.Token.Bundle()}))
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
	text, err := t.config(s, e)
	if err != nil {
		return err
	}
	f := s.ConfigFile("cloudflared.yml", name+".service", bundle.Text(text))
	b.File(f)
	config := f.Path
	// The credentials live on a tmpfs of the container's own, owned by its
	// user.
	wi, ok := workloadidentity.Of(s.Facets)
	if !ok {
		return fmt.Errorf("sets no workloadidentity, which its edge.cloudflared acts through cloudflare-sts with")
	}
	spec := workloadidentity.BrokerSidecar(wi, s.Name, "cloudflared", t.Image, sts.URL, sts.SPIFFEID+":tunnel")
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
func (t *Cloudflared) config(s modules.Service, e *edge.Edge) (string, error) {
	type originRequest struct {
		OriginServerName string `json:"originServerName"`
	}
	type rule struct {
		Hostname      string         `json:"hostname,omitempty"`
		Service       string         `json:"service"`
		OriginRequest *originRequest `json:"originRequest,omitempty"`
	}
	var ingress []rule
	if proxy, ok := modules.Find[https.Proxy](s.Facets); ok {
		if t.Port != 0 {
			return "", fmt.Errorf("edge.cloudflared.port is set, but the tunnel goes through https")
		}
		domains := e.Domains
		if len(domains) == 0 {
			domains = proxy.Hostnames()
		}
		for _, d := range domains {
			ingress = append(ingress, rule{Hostname: d, Service: "https://localhost:443", OriginRequest: &originRequest{d}})
		}
	} else {
		if len(e.Domains) == 0 || t.Port == 0 {
			return "", fmt.Errorf("edge.cloudflared sets an id without https, so it needs edge.domains and a port")
		}
		for _, d := range e.Domains {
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
