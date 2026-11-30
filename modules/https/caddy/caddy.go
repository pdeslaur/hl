// Package caddy serves services over HTTPS through a Caddy sidecar: an
// implementation of the https concept, https.caddy.
package caddy

import (
	"embed"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/pod"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

func init() {
	modules.Register("https.caddy", func() any { return new(Caddy) })
}

// Caddy mirrors #Caddy, a service's https.caddy.
type Caddy struct {
	ACME  ACME   `json:"acme"`
	Image string `json:"image"`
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
	Generic            *Generic    `json:"generic,omitempty"`
	Resolvers          []string    `json:"resolvers"`
	PropagationDelay   string      `json:"propagationDelay"`
	PropagationTimeout string      `json:"propagationTimeout"`
}

// Cloudflare mirrors #ACMEDNS.cloudflare.
type Cloudflare struct {
	Token modules.Secret `json:"token"`
}

// Generic mirrors #Generic: a DNS provider by its Caddy module's name, the
// secrets in its sidecar's environment, and its block's lines.
type Generic struct {
	Provider string                    `json:"provider"`
	Env      map[string]modules.Secret `json:"env"`
	Options  map[string]string         `json:"options"`
}

// Ports returns the ports the sidecar listens on in the pod.
func (c *Caddy) Ports() map[int]string {
	return map[int]string{80: "the Caddy sidecar", 443: "the Caddy sidecar", 2019: "the Caddy sidecar"}
}

// Extend adds a Caddy sidecar obtaining certificates for the domains, as
// acme says, and proxying them to the port on localhost, the volume holding
// its certificates.
func (c *Caddy) Extend(s modules.Service, h *https.HTTPS, p *pod.Pod, b *modules.Builder) error {
	if s.NetNS == "" {
		return fmt.Errorf("https needs a macvlan network")
	}
	// Caddy answers its certificates' challenges through cloudflare-sts,
	// or Cloudflare's API with a token.
	if a := c.ACME; a.DNS == nil && a.Internal == nil {
		return fmt.Errorf("https.caddy.acme sets neither dns nor internal")
	}
	var sts *modules.CloudflareSTS
	if d := c.ACME.DNS; d != nil && d.CloudflareSTS != nil {
		var err error
		if sts, err = s.Broker(); err != nil {
			return err
		}
	}
	if err := c.caddyfile(s, h, b, sts); err != nil {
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
	if d := c.ACME.DNS; d != nil && d.Cloudflare != nil {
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
	if d := c.ACME.DNS; d != nil && d.Generic != nil {
		// The provider's secrets, by the names its options read, beside the
		// sidecar's own.
		set := func(name string) bool {
			return slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") }) ||
				slices.ContainsFunc(secrets, func(s string) bool { return strings.HasSuffix(s, ",target="+name) })
		}
		for _, name := range slices.Sorted(maps.Keys(d.Generic.Env)) {
			if set(name) {
				return fmt.Errorf("https.caddy.acme.dns.generic.env.%s is set by the Caddy sidecar", name)
			}
			sec := s.Name + "-caddy-dns-" + strings.ReplaceAll(strings.ToLower(name), "_", "-")
			secret(sec, d.Generic.Env[name])
			secrets = append(secrets, sec+",type=env,target="+name)
		}
	}
	p.Volume("caddy")
	p.Add(&pod.Container{
		Image:          c.Image,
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
	return nil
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
func (c *Caddy) caddyfile(s modules.Service, h *https.HTTPS, b *modules.Builder, sts *modules.CloudflareSTS) error {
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
	var callers []mtls.Limited
	if m, ok := modules.Find[*mtls.MTLS](s.Facets); ok {
		callers = m.Limited()
	}
	for _, c := range callers {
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
		"Auth":           auth,
		"HTTP3":          h.HTTP3,
		"SendTimeout":    h.Timeouts.Send,
		"ClientIPHeader": clientIPHeader(s),
		"Limited":        limits,
		"Domains":        strings.Join(h.Domains, ", "),
		"Port":           h.Port,
		"Routes":         routes,
		"Name":           s.Name,
		"ACME":           c.ACME,
		"STS":            sts,
	})
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: s.Config + "/Caddyfile.proxy", Owner: s.Owner, Mode: 0o644, Unit: s.Name + "-proxy.service", Parts: sp.parts(text)})
	return nil
}

// clientIPHeader returns the header carrying the client's address from
// what is in front of the proxy, if anything is.
func clientIPHeader(s modules.Service) string {
	if f, ok := modules.Find[https.Front](s.Facets); ok {
		return f.ClientIPHeader()
	}
	return ""
}
