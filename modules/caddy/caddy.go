// Package caddy serves services over HTTPS through a Caddy sidecar: the
// https facet.
package caddy

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/spire"
	"github.com/pdeslaur/hl/pod"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

func init() {
	modules.Register("service.https", func() any { return new(HTTPS) })
}

// HTTPS mirrors #HTTPS, a service's https field.
type HTTPS struct {
	Port     int      `json:"port"`
	Domains  []string `json:"domains"`
	Routes   []Route  `json:"routes"`
	Auth     *Auth    `json:"auth,omitempty"`
	Tunnel   *Tunnel  `json:"tunnel,omitempty"`
	HTTP3    bool     `json:"http3"`
	Timeouts Timeouts `json:"timeouts"`
	ACME     ACME     `json:"acme"`
	Image    string   `json:"image"`
}

// Timeouts mirrors #HTTPS.timeouts.
type Timeouts struct {
	Send string `json:"send,omitempty"`
}

// ACME mirrors #ACME: dns or internal.
type ACME struct {
	Email    string    `json:"email,omitempty"`
	DNS      *ACMEDNS  `json:"dns,omitempty"`
	Internal *struct{} `json:"internal,omitempty"`
}

// ACMEDNS mirrors #ACMEDNS: one provider, and Caddy's DNS-01 settings.
type ACMEDNS struct {
	Cloudflare         *Cloudflare `json:"cloudflare,omitempty"`
	CloudflareSTS      *struct{}   `json:"cloudflareSTS,omitempty"`
	Resolvers          []string    `json:"resolvers"`
	PropagationDelay   string      `json:"propagationDelay"`
	PropagationTimeout string      `json:"propagationTimeout"`
}

// Cloudflare mirrors #ACMEDNS.cloudflare.
type Cloudflare struct {
	Token modules.Secret `json:"token"`
}

// Tunnel mirrors #HTTPS.tunnel: a token or an id.
type Tunnel struct {
	Token *modules.Secret `json:"token,omitempty"`
	ID    string          `json:"id,omitempty"`
	Image string          `json:"image"`
}

// Route mirrors #HTTPS.routes.
type Route struct {
	Port  int      `json:"port"`
	Paths []string `json:"paths"`
}

// Auth mirrors #Auth.
type Auth struct {
	Issuer          string                    `json:"issuer"`
	ClientID        string                    `json:"clientID"`
	ClientSecret    *modules.Secret           `json:"clientSecret,omitempty"`
	ClientAssertion string                    `json:"clientAssertion,omitempty"`
	BypassPaths     []string                  `json:"bypassPaths"`
	BypassQuery     modules.Ordered           `json:"bypassQuery"`
	BypassHeaders   map[string]modules.Secret `json:"bypassHeaders"`
	SetHeaders      map[string]modules.Secret `json:"setHeaders"`
	Paths           []string                  `json:"paths"`
	ForwardClaims   map[string]string         `json:"forwardClaims"`
	LogoutPath      string                    `json:"logoutPath,omitempty"`
	CookieDomain    string                    `json:"cookieDomain,omitempty"`
	Refresh         bool                      `json:"refresh"`
	TouchIcon       string                    `json:"touchIcon,omitempty"`
}

// Ports returns the ports the sidecars listen on in the pod, and what each
// is, which the pod's other listeners can't take.
func (h *HTTPS) Ports() map[int]string {
	ports := map[int]string{80: "the Caddy sidecar", 443: "the Caddy sidecar", 2019: "the Caddy sidecar", h.Port: "https.port"}
	for _, r := range h.Routes {
		ports[r.Port] = "a route"
	}
	return ports
}

// broker returns the cloudflare-sts broker Caddy or cloudflared acts
// through, which needs spiffe.
func broker(s modules.Service) (*modules.CloudflareSTS, error) {
	if s.CloudflareSTS == nil {
		return nil, fmt.Errorf("sets no cloudflareSTS, which its https, tunnel or smtp acts through")
	}
	if !s.Spiffe {
		return nil, fmt.Errorf("sets no spiffe, which its https, tunnel or smtp acts through cloudflare-sts with")
	}
	return s.CloudflareSTS, nil
}

// Extend adds a Caddy sidecar obtaining certificates for the domains, as
// acme says, and proxying them to the port on localhost, the volume holding
// its certificates, and a cloudflared sidecar connecting the pod to a
// Cloudflare tunnel.
func (h *HTTPS) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	if s.NetNS == "" {
		return fmt.Errorf("https needs a macvlan network")
	}
	// Caddy answers its certificates' challenges through cloudflare-sts,
	// or Cloudflare's API with a token.
	if a := h.ACME; a.DNS == nil && a.Internal == nil {
		return fmt.Errorf("https.acme sets neither dns nor internal")
	}
	var sts *modules.CloudflareSTS
	if d := h.ACME.DNS; d != nil && d.CloudflareSTS != nil {
		var err error
		if sts, err = broker(s); err != nil {
			return err
		}
	}
	if err := h.caddyfile(s, b, sts); err != nil {
		return err
	}
	var secrets []string
	env := []string{"XDG_DATA_HOME=/data"}
	vols := []string{
		s.Config + "/Caddyfile.proxy:/etc/caddy/Caddyfile.proxy:ro,z",
		s.Name + "-caddy.volume:/data:z",
	}
	if s.Spiffe {
		// The Workload API, as a container's workloadAPI gives it, for
		// cloudflare-sts and a client assertion.
		env = append(env, "SPIFFE_ENDPOINT_SOCKET=unix://"+spire.SocketDir+"/api.sock")
		vols = append(vols, spire.SocketDir+":"+spire.SocketDir+":ro")
	}
	secret := func(name string, sec modules.Secret) {
		b.Secret(bundle.PodmanSecret{User: s.Name, Name: name, Unit: s.Pod, Parts: []bundle.Part{{Secret: sec.Bundle()}}})
	}
	if d := h.ACME.DNS; d != nil && d.Cloudflare != nil {
		token := s.Name + "-caddy-cloudflare"
		secret(token, d.Cloudflare.Token)
		secrets = append(secrets, token+",type=env,target=CLOUDFLARE_API_TOKEN")
	}
	if a := h.Auth; a != nil {
		switch {
		case a.ClientSecret != nil:
			oidc := s.Name + "-caddy-oidc"
			secret(oidc, *a.ClientSecret)
			secrets = append(secrets, oidc+",type=env,target=CADDY_OIDC_CLIENT_SECRET")
		case a.ClientAssertion != "":
			// Signed with the JWT-SVIDs Caddy already fetches.
		default:
			return fmt.Errorf("https.auth sets neither clientSecret nor clientAssertion")
		}
	}
	p.Volume("caddy")
	p.Add(&pod.Container{
		Image:          h.Image,
		AddCapability:  []string{"NET_BIND_SERVICE"},
		AutoUpdate:     "registry",
		Name:           s.Name + "-proxy",
		DropCapability: []string{"ALL"},
		Environment:    env,
		Exec:           "--config /etc/caddy/Caddyfile.proxy",
		Group:          "10001",
		Secret:         secrets,
		User:           "10001",
		Volume:         vols,
	})

	t := h.Tunnel
	if t == nil {
		return nil
	}
	if t.Token != nil {
		token := s.Name + "-tunnel-token"
		secret(token, *t.Token)
		p.Add(&pod.Container{
			Image:           t.Image,
			AutoUpdate:      "registry",
			Name:            s.Name + "-cloudflared",
			DropCapability:  []string{"ALL"},
			Exec:            "tunnel --no-autoupdate run",
			Group:           "10001",
			NoNewPrivileges: true,
			Secret:          []string{token + ",type=env,target=TUNNEL_TOKEN"},
			User:            "10001",
		})
		return nil
	}
	sts, err := broker(s)
	if err != nil {
		return err
	}
	text, err := cloudflaredConfig(h.Domains)
	if err != nil {
		return err
	}
	config := s.Config + "/cloudflared.yml"
	b.File(bundle.File{Path: config, Owner: s.Owner, Mode: 0o644, Unit: s.Name + "-cloudflared.service", Parts: []bundle.Part{bundle.Text(text)}})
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

// cloudflaredConfig returns the config of a locally-managed tunnel's
// cloudflared: each of domains to the Caddy sidecar, which serves it with its
// certificate, and a 404 for anything else.
func cloudflaredConfig(domains []string) (string, error) {
	type originRequest struct {
		OriginServerName string `json:"originServerName"`
	}
	type rule struct {
		Hostname      string         `json:"hostname,omitempty"`
		Service       string         `json:"service"`
		OriginRequest *originRequest `json:"originRequest,omitempty"`
	}
	var ingress []rule
	for _, d := range domains {
		ingress = append(ingress, rule{Hostname: d, Service: "https://localhost:443", OriginRequest: &originRequest{d}})
	}
	ingress = append(ingress, rule{Service: "http_status:404"})
	b, err := json.MarshalIndent(map[string]any{"ingress": ingress}, "", "  ")
	if err != nil {
		return "", err
	}
	// YAML is a superset of JSON.
	return string(b) + "\n", nil
}

// secretParts renders text with secrets: mark stands for a secret while
// rendering, and parts splits the result around the marks.
type secretParts struct{ secrets []bundle.Secret }

func (s *secretParts) mark(sec bundle.Secret) string {
	s.secrets = append(s.secrets, sec)
	return fmt.Sprintf("\x00%d\x00", len(s.secrets)-1)
}

func (s *secretParts) parts(text string) []bundle.Part {
	var parts []bundle.Part
	for i, chunk := range strings.Split(text, "\x00") {
		if i%2 == 0 {
			parts = append(parts, bundle.Text(chunk))
			continue
		}
		n, _ := strconv.Atoi(chunk)
		parts = append(parts, bundle.Part{Secret: &s.secrets[n]})
	}
	return parts
}

// touchIconPaths are where browsers look for a site's icon when its pages
// don't name one.
var touchIconPaths = []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png"}

// caddyAuth is #Auth as the Caddyfile writes it.
type caddyAuth struct {
	Issuer, ClientID, CookieDomain string
	ClientAssertion                string
	Refresh                        bool
	TouchIcon, TouchIconPaths      string
	BypassPaths, BypassQuery       string
	BypassHeaders, SetHeaders      []caddyHeader
	Bypass                         bool
	// Paths, with the callback and the logout path, are the only ones
	// authenticated, when set.
	Paths string
	// Claims are forward_claim's arguments, the claim then the header.
	Claims []caddyHeader
	// LogoutPath signs the user out, when set.
	LogoutPath string
}

// callbackPath is where caddy-pocketid takes PocketID's redirect.
const callbackPath = "/auth/callback"

// caddyHeader is a header whose value is a secret's mark.
type caddyHeader struct{ Name, Value string }

// caddyfile adds the Caddy sidecar's Caddyfile.
func (h *HTTPS) caddyfile(s modules.Service, b *modules.Builder, sts *modules.CloudflareSTS) error {
	var sp secretParts
	headers := func(m map[string]modules.Secret) []caddyHeader {
		var hs []caddyHeader
		for _, name := range slices.Sorted(maps.Keys(m)) {
			hs = append(hs, caddyHeader{name, sp.mark(*m[name].Bundle())})
		}
		return hs
	}
	var auth *caddyAuth
	if a := h.Auth; a != nil {
		var iconPaths string
		bypassPaths := a.BypassPaths
		if a.TouchIcon != "" {
			bypassPaths = append(slices.Clone(bypassPaths), touchIconPaths...)
			iconPaths = strings.Join(touchIconPaths, " ")
		}
		auth = &caddyAuth{
			Issuer:          a.Issuer,
			ClientID:        a.ClientID,
			ClientAssertion: a.ClientAssertion,
			CookieDomain:    a.CookieDomain,
			LogoutPath:      a.LogoutPath,
			Refresh:         a.Refresh,
			TouchIcon:       a.TouchIcon,
			TouchIconPaths:  iconPaths,
			BypassPaths:     strings.Join(bypassPaths, " "),
			BypassHeaders:   headers(a.BypassHeaders),
			SetHeaders:      headers(a.SetHeaders),
		}
		var query []string
		for _, q := range a.BypassQuery {
			query = append(query, q.Key+"="+q.Value)
		}
		auth.BypassQuery = strings.Join(query, " ")
		if len(a.Paths) > 0 {
			paths := append(slices.Clone(a.Paths), callbackPath)
			if a.LogoutPath != "" {
				paths = append(paths, a.LogoutPath)
			}
			auth.Paths = strings.Join(paths, " ")
		}
		for _, claim := range slices.Sorted(maps.Keys(a.ForwardClaims)) {
			auth.Claims = append(auth.Claims, caddyHeader{claim, a.ForwardClaims[claim]})
		}
		auth.Bypass = auth.Paths != "" || auth.BypassPaths != "" || auth.BypassQuery != "" || len(auth.BypassHeaders) > 0
	}
	if auth != nil && len(h.Routes) > 0 {
		return fmt.Errorf("https.routes would bypass auth")
	}
	type route struct {
		Port  int
		Paths string
	}
	var routes []route
	for _, rt := range h.Routes {
		routes = append(routes, route{rt.Port, strings.Join(rt.Paths, " ")})
	}
	type limited struct {
		Caller         string
		Listen, Target int
		Get            []string
		// Allowed is a CEL expression matching the caller's requests, any of
		// them; #Request's patterns keep quotes out of it.
		Allowed string
		// Query replaces each request's query string when set, encoded.
		Query       string
		DropHeaders []string
	}
	var limits []limited
	for _, c := range s.Limited {
		var allowed []string
		for _, r := range c.Requests {
			allowed = append(allowed, fmt.Sprintf("(method('%s') && path('%s'))", r.Method, r.Path))
		}
		q := url.Values{}
		for k, v := range c.Query {
			q.Set(k, v)
		}
		limits = append(limits, limited{c.Caller, c.Listen, c.Target, c.Get, strings.Join(allowed, " || "), q.Encode(), c.DropHeaders})
	}
	text, err := modules.Render(tmpl, "Caddyfile.proxy.tmpl", map[string]any{
		"Auth":        auth,
		"HTTP3":       h.HTTP3,
		"SendTimeout": h.Timeouts.Send,
		"Tunnel":      h.Tunnel != nil,
		"Limited":     limits,
		"Domains":     strings.Join(h.Domains, ", "),
		"Port":        h.Port,
		"Routes":      routes,
		"Name":        s.Name,
		"ACME":        h.ACME,
		"STS":         sts,
	})
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: s.Config + "/Caddyfile.proxy", Owner: s.Owner, Mode: 0o644, Unit: s.Name + "-proxy.service", Parts: sp.parts(text)})
	return nil
}
