// Package caddy serves services over HTTPS through a Caddy sidecar: an
// implementation of the https concept, https.caddy.
package caddy

import (
	"cmp"
	"embed"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/modules/cloudflarests"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/workloadidentity"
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
	Email    string         `json:"email,omitempty"`
	DNS      *certs.ACMEDNS `json:"dns,omitempty"`
	Internal *struct{}      `json:"internal,omitempty"`
}

// Ports returns the ports the sidecar listens on in the pod.
func (c *Caddy) Ports() map[int]string {
	return map[int]string{80: "the Caddy sidecar", 443: "the Caddy sidecar"}
}

// Extend adds a Caddy sidecar obtaining certificates for the domains, as
// acme says, and proxying them to the port on localhost, the volume holding
// its certificates.
func (c *Caddy) Extend(s modules.Service, h *https.HTTPS, p *pod.Pod, b *modules.Builder) error {
	if _, err := s.RequireNamespace("https"); err != nil {
		return err
	}
	// Caddy answers its certificates' challenges through cloudflare-sts,
	// or Cloudflare's API with a token.
	if a := c.ACME; a.DNS == nil && a.Internal == nil {
		return fmt.Errorf("https.caddy.acme sets neither dns nor internal")
	}
	var sts *cloudflarests.Broker
	if d := c.ACME.DNS; d != nil && d.CloudflareSTS != nil {
		var err error
		if sts, err = cloudflarests.For(s); err != nil {
			return err
		}
	}
	if err := c.caddyfile(s, h, b, sts); err != nil {
		return err
	}
	var secrets []string
	env := []string{"XDG_DATA_HOME=/data"}
	const volume = "caddy"
	vols := []string{
		s.Config + "/Caddyfile.proxy:/etc/caddy/Caddyfile.proxy:ro,z",
		pod.VolumeUnit(s.Name, volume) + ":/data:z",
	}
	if wi, ok := workloadidentity.Of(s.Facets); ok {
		// The Workload API, as a container's workloadAPI gives it, for
		// cloudflare-sts and a client assertion.
		api := wi.WorkloadAPI()
		env = append(env, api.Env())
		vols = append(vols, api.Volume)
	}
	secret := func(name string, sec modules.Secret) {
		b.Secret(s.PodmanSecret(name, bundle.Part{Secret: sec.Bundle()}))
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
			v := d.Generic.Env[name]
			if !v.IsSecret() {
				env = append(env, pod.QuoteEnv(name+"="+v.Text))
				continue
			}
			sec := s.Name + "-caddy-dns-" + strings.ReplaceAll(strings.ToLower(name), "_", "-")
			b.Secret(s.PodmanSecret(sec, v.Part()))
			secrets = append(secrets, sec+",type=env,target="+name)
		}
	}
	p.Volume(volume)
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
	Paths  string
	Claims []caddyClaim
	// Scopes are scope's arguments, and ForwardIDToken the header taking the
	// user's ID token, when set.
	Scopes, ForwardIDToken string
	// CallbackPath takes the issuer's redirect, when not the default.
	CallbackPath string
	// LogoutPath signs the user out, when set.
	LogoutPath string
}

// caddyBearer is #Bearer as the Caddyfile writes it.
type caddyBearer struct {
	Issuer, Resource string
	ClientIDs        string
	Claims           []caddyClaim
}

// defaultCallbackPath is where caddy-pocketid takes the issuer's redirect
// unless told otherwise.
const defaultCallbackPath = "/auth/callback"

// caddyHeader is a header whose value is a secret's mark.
type caddyHeader struct{ Name, Value string }

// caddyClaim is a claim of the signed-in user, and the request header that
// forwards it to the service.
type caddyClaim struct{ Claim, Header string }

// caddyClaims returns the claims to forward, each with its header, sorted by
// claim.
func caddyClaims(forward map[string]string) []caddyClaim {
	var cs []caddyClaim
	for _, claim := range slices.Sorted(maps.Keys(forward)) {
		cs = append(cs, caddyClaim{claim, forward[claim]})
	}
	return cs
}

// secretHeaders returns the request headers to keep out of the logs: usual API
// key headers, and those auth names, if any, that hold a secret or the user's
// ID token. The names are canonical, as Caddy logs them: its filter is
// case-sensitive.
func secretHeaders(a *https.Auth) []string {
	names := []string{"X-Api-Key", "X-Emby-Token", "X-MediaBrowser-Token"}
	if a != nil {
		names = slices.AppendSeq(names, maps.Keys(a.BypassHeaders))
		names = slices.AppendSeq(names, maps.Keys(a.SetHeaders))
		if a.ForwardIDToken != "" {
			names = append(names, a.ForwardIDToken)
		}
	}
	for i, name := range names {
		names[i] = http.CanonicalHeaderKey(name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// caddyfile adds the Caddy sidecar's Caddyfile.
func (c *Caddy) caddyfile(s modules.Service, h *https.HTTPS, b *modules.Builder, sts *cloudflarests.Broker) error {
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
			Scopes:          strings.Join(a.Scopes, " "),
			ForwardIDToken:  a.ForwardIDToken,
			CallbackPath:    a.CallbackPath,
			LogoutPath:      a.LogoutPath,
			Refresh:         a.Refresh,
			TouchIcon:       a.TouchIcon,
			TouchIconPaths:  iconPaths,
			BypassPaths:     strings.Join(bypassPaths, " "),
			BypassHeaders:   headers(a.BypassHeaders),
			SetHeaders:      headers(a.SetHeaders),
			Claims:          caddyClaims(a.ForwardClaims),
		}
		var query []string
		for _, q := range a.BypassQuery {
			query = append(query, q.Key+"="+q.Value)
		}
		auth.BypassQuery = strings.Join(query, " ")
		if len(a.Paths) > 0 {
			paths := append(slices.Clone(a.Paths), cmp.Or(a.CallbackPath, defaultCallbackPath))
			if a.LogoutPath != "" {
				paths = append(paths, a.LogoutPath)
			}
			auth.Paths = strings.Join(paths, " ")
		}
		auth.Bypass = auth.Paths != "" || auth.BypassPaths != "" || auth.BypassQuery != "" || len(auth.BypassHeaders) > 0
	}
	if auth != nil && len(h.Routes) > 0 {
		return fmt.Errorf("https.routes would bypass auth")
	}
	var bearer *caddyBearer
	if bt := h.Bearer; bt != nil {
		if auth != nil {
			return fmt.Errorf("https sets both auth and bearer")
		}
		if len(h.Routes) > 0 {
			return fmt.Errorf("https.routes would bypass bearer")
		}
		bearer = &caddyBearer{
			Issuer:    bt.Issuer,
			Resource:  bt.Resource,
			ClientIDs: strings.Join(bt.ClientIDs, " "),
			Claims:    caddyClaims(bt.ForwardClaims),
		}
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
		// Callers names the callers sharing the listener.
		Callers        string
		Listen, Target int
		Get            []string
		// Allowed is a CEL expression matching the caller's requests, any of
		// them; #Request's patterns keep quotes out of it.
		Allowed string
		// Query, encoded, replaces each request's query string when
		// ReplaceQuery is set. It is empty to remove the string.
		ReplaceQuery bool
		Query        string
		DropHeaders  []string
	}
	var limits []limited
	var callers []https.LimitedListener
	if l, ok := modules.Find[https.Limiter](s.Facets); ok {
		callers = l.LimitedListeners()
	}
	for _, c := range callers {
		var allowed []string
		for _, r := range c.Requests {
			allowed = append(allowed, allowedExpr(r))
		}
		q := url.Values{}
		for k, v := range c.Query {
			q.Set(k, v)
		}
		limits = append(limits, limited{strings.Join(c.Callers, ", "), c.Listen, c.Target, c.Get, strings.Join(allowed, " || "), c.Query != nil, q.Encode(), c.DropHeaders})
	}
	text, err := modules.Render(tmpl, "Caddyfile.proxy.tmpl", map[string]any{
		"Auth":           auth,
		"SecretHeaders":  secretHeaders(h.Auth),
		"Bearer":         bearer,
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
	b.File(s.ConfigFile("Caddyfile.proxy", s.Name+"-proxy.service", sp.parts(text)...))
	return nil
}

// allowedExpr returns a CEL expression matching the requests r allows. Caddy's
// path matcher compares a cleaned, lowercased copy of the path, but the proxy
// forwards the path as sent, so the expression checks that one too: its case,
// and that it has no dot segment for the target to resolve.
func allowedExpr(r https.AllowedRequest) string {
	const sent = "{http.request.uri.path}"
	match := fmt.Sprintf("%s == '%s'", sent, r.Path)
	if prefix, ok := strings.CutSuffix(r.Path, "*"); ok {
		match = fmt.Sprintf("%s.startsWith('%s')", sent, prefix)
	}
	return fmt.Sprintf("(method('%s') && path('%s') && %s && !%s.matches('(^|/)[.][.]?(/|$)'))", r.Method, r.Path, match, sent)
}

// clientIPHeader returns the header carrying the client's address from
// what is in front of the proxy, if anything is.
func clientIPHeader(s modules.Service) string {
	if f, ok := modules.Find[https.Front](s.Facets); ok {
		return f.ClientIPHeader()
	}
	return ""
}
