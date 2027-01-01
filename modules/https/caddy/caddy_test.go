package caddy

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/modules/cloudflarests"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/pod"
)

// front is a facet in front of the proxy.
type front struct{}

func (front) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
func (front) ClientIPHeader() string                                   { return "X-Client" }

// limiter is a facet asking the proxy for limited-caller listeners.
type limiter []https.LimitedListener

func (limiter) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
func (l limiter) LimitedListeners() []https.LimitedListener              { return l }

func service() modules.Service {
	return modules.Service{Name: "svc", Owner: "svc:svc", Config: "/home/svc/.config", Pod: "svc-pod.service", Namespace: &modules.Namespace{Path: "/run/user/2099/netns/svc"}}
}

func extend(t *testing.T, h *https.HTTPS, s modules.Service) (*bundle.Bundle, *pod.Pod, error) {
	t.Helper()
	b := &bundle.Bundle{}
	p := &pod.Pod{Name: s.Name}
	mb := modules.NewBuilder(b, s.Name, map[string]string{})
	if err := h.Extend(s, p, mb); err != nil {
		return nil, nil, err
	}
	return b, p, mb.Err()
}

// TestExtend checks the Caddy sidecar: its Caddyfile, with the send timeout
// and a limited caller, trusting what is in front of it, its volume and its
// token as a podman secret.
func TestExtend(t *testing.T) {
	h := &https.HTTPS{
		Port: 8080, Domains: []string{"svc.example"}, HTTP3: true,
		Timeouts: https.Timeouts{Send: "5m"},
		Impl:     &Caddy{Image: "x.io/caddy", ACME: ACME{DNS: &certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}}},
	}
	s := service()
	s.Facets = []modules.Facet{front{}, limiter{{
		Callers:  []string{"api", "web"},
		Listen:   2020,
		Target:   8080,
		Requests: []https.AllowedRequest{{Method: "POST", Path: "/hook"}, {Method: "PUT", Path: "/api/events/*"}},
	}}}
	b, p, err := extend(t, h, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 1 || b.Files[0].Path != "/home/svc/.config/Caddyfile.proxy" || b.Files[0].Unit != "svc-proxy.service" {
		t.Fatalf("files = %+v", b.Files)
	}
	caddyfile := b.Files[0].Parts[0].Text
	// Each request's path is checked as sent too, exactly or by prefix.
	const allowed = "@allowed expression `" +
		"(method('POST') && path('/hook') && {http.request.uri.path} == '/hook' && !{http.request.uri.path}.matches('(^|/)[.][.]?(/|$)'))" +
		" || " +
		"(method('PUT') && path('/api/events/*') && {http.request.uri.path}.startsWith('/api/events/') && !{http.request.uri.path}.matches('(^|/)[.][.]?(/|$)'))`"
	for _, want := range []string{"write_idle 5m", "client_ip_headers X-Client", "# api, web: these requests only", "admin off", "http://:2020 {", allowed} {
		if !strings.Contains(caddyfile, want) {
			t.Errorf("Caddyfile lacks %q:\n%s", want, caddyfile)
		}
	}
	if strings.Contains(caddyfile, "http://:2021") {
		t.Errorf("Caddyfile has a listener for each of the callers sharing one:\n%s", caddyfile)
	}
	var names []string
	for _, sec := range b.Secrets {
		names = append(names, sec.Name)
	}
	if strings.Join(names, " ") != "svc-caddy-cloudflare" {
		t.Errorf("secrets = %v", names)
	}
	if v := p.Volumes(); len(v) != 1 || v[0] != "caddy" {
		t.Errorf("volumes = %v", v)
	}
	if c := p.Container("svc-proxy"); c == nil || c.Image != "x.io/caddy" {
		t.Errorf("proxy = %+v", c)
	}
}

// TestLimitedQuery checks that a limited caller's query string is replaced
// when query is set, removed when it is empty, and passed when it isn't set.
func TestLimitedQuery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query map[string]string
		// want is the rewrite, if any.
		want string
	}{
		{"unset", nil, ""},
		{"empty", map[string]string{}, "rewrite * {path}?"},
		{"set", map[string]string{"source": "pi01"}, "rewrite * {path}?source=pi01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &https.HTTPS{
				Port: 8080, Domains: []string{"svc.example"},
				Impl: &Caddy{Image: "x.io/caddy", ACME: ACME{Internal: &struct{}{}}},
			}
			s := service()
			s.Facets = []modules.Facet{limiter{{
				Callers: []string{"api"}, Listen: 2020, Target: 8080,
				Requests: []https.AllowedRequest{{Method: "POST", Path: "/api/events/*"}},
				Query:    tc.query,
			}}}
			b, _, err := extend(t, h, s)
			if err != nil {
				t.Fatal(err)
			}
			caddyfile := b.Files[0].Parts[0].Text
			var got string
			for line := range strings.Lines(caddyfile) {
				if line = strings.TrimSpace(line); strings.HasPrefix(line, "rewrite ") {
					got = line
				}
			}
			if got != tc.want {
				t.Errorf("rewrite = %q, want %q:\n%s", got, tc.want, caddyfile)
			}
			if got, want := strings.Contains(caddyfile, "these requests only, query replaced."), tc.query != nil; got != want {
				t.Errorf("comment says the query is replaced = %v, want %v:\n%s", got, want, caddyfile)
			}
		})
	}
}

// TestPorts checks the ports no other listener in the pod can take: the
// sidecar's, the app's and each route's.
func TestPorts(t *testing.T) {
	h := &https.HTTPS{Port: 8080, Routes: []https.Route{{Port: 9000, Paths: []string{"/api/*"}}}, Impl: &Caddy{}}
	want := map[int]string{80: "the Caddy sidecar", 443: "the Caddy sidecar", 8080: "https.port", 9000: "a route"}
	if got := h.Ports(); !maps.Equal(got, want) {
		t.Errorf("ports = %v, want %v", got, want)
	}
}

// TestExtendRefuses checks what https needs: a macvlan network, and
// workloadidentity and cloudflareSTS to act through cloudflare-sts.
func TestExtendRefuses(t *testing.T) {
	sts := ACME{DNS: &certs.ACMEDNS{CloudflareSTS: &struct{}{}}}
	for _, tc := range []struct {
		name string
		s    func() modules.Service
		want string
	}{
		{"no macvlan", func() modules.Service { s := service(); s.Namespace = nil; return s }, "needs a macvlan network"},
		{"no broker", service, "sets no cloudflareSTS"},
		{"no workloadidentity", func() modules.Service {
			s := service()
			s.Facets = []modules.Facet{&cloudflarests.CloudflareSTS{URL: "https://sts"}}
			return s
		}, "sets no workloadidentity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := extend(t, &https.HTTPS{Port: 8080, Domains: []string{"svc.example"}, Impl: &Caddy{ACME: sts}}, tc.s())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestGenericDNS checks a provider named by its Caddy module: its block's
// lines in the Caddyfile, and its secrets in the sidecar's environment, never
// in the Caddyfile.
func TestGenericDNS(t *testing.T) {
	generic := &certs.Generic{
		Provider: "porkbun",
		Env: map[string]certs.EnvValue{
			"PB_SECRET": {Env: "LAB_PB_SECRET"},
			"PB_KEY":    {Env: "LAB_PB_KEY", HMAC: "svc"},
			"PB_REGION": {Text: "eu west"},
		},
		Options: map[string]string{"api_secret_key": "{env.PB_SECRET}", "api_key": "{env.PB_KEY}"},
	}
	h := &https.HTTPS{Port: 8080, Domains: []string{"svc.example"}, Impl: &Caddy{ACME: ACME{DNS: &certs.ACMEDNS{Generic: generic}}}}
	b, p, err := extend(t, h, service())
	if err != nil {
		t.Fatal(err)
	}
	caddyfile := b.Files[0].Parts[0].Text
	want := `
        dns porkbun {
            api_key {env.PB_KEY}
            api_secret_key {env.PB_SECRET}
        }
`
	if !strings.Contains(caddyfile, want) {
		t.Errorf("Caddyfile lacks %q:\n%s", want, caddyfile)
	}
	if c := p.Container("svc-proxy"); c == nil || strings.Join(c.Secret, " ") != "svc-caddy-dns-pb-key,type=env,target=PB_KEY svc-caddy-dns-pb-secret,type=env,target=PB_SECRET" {
		t.Errorf("proxy = %+v", c)
	}
	if len(b.Secrets) != 2 || b.Secrets[0].Name != "svc-caddy-dns-pb-key" || b.Secrets[0].Parts[0].Secret.Ref != "LAB_PB_KEY" || b.Secrets[0].Parts[0].Secret.HMAC != "svc" {
		t.Errorf("secrets = %+v", b.Secrets)
	}
	// Text is the sidecar's environment, not a secret.
	if c := p.Container("svc-proxy"); c == nil || !slices.Contains(c.Environment, `"PB_REGION=eu west"`) {
		t.Errorf("proxy environment lacks PB_REGION: %+v", c)
	}

	// Without options, the provider reads its own environment.
	generic.Options = nil
	if b, _, err = extend(t, h, service()); err != nil {
		t.Fatal(err)
	}
	if caddyfile := b.Files[0].Parts[0].Text; !strings.Contains(caddyfile, "        dns porkbun\n") {
		t.Errorf("Caddyfile lacks a bare dns porkbun:\n%s", caddyfile)
	}

	// A name the sidecar sets itself is refused.
	for _, name := range []string{"XDG_DATA_HOME", "CADDY_OIDC_CLIENT_SECRET"} {
		generic.Env = map[string]certs.EnvValue{name: {Env: "X"}}
		h.Auth = &https.Auth{ClientSecret: &modules.Secret{Env: "OIDC"}}
		if _, _, err := extend(t, h, service()); err == nil || !strings.Contains(err.Error(), "generic.env."+name+" is set by the Caddy sidecar") {
			t.Errorf("env %s: err = %v", name, err)
		}
	}
}

// TestCallbackPath checks the issuer's redirect: caddy-pocketid's default
// unless the service serves it itself, and among the paths needing auth
// either way.
func TestCallbackPath(t *testing.T) {
	for _, tc := range []struct {
		name, callbackPath string
		want, unwanted     []string
	}{
		{"default", "", []string{"path /account/* /auth/callback\n"}, []string{"callback_path"}},
		{"own", "/sso/callback", []string{"path /account/* /sso/callback\n", "callback_path /sso/callback\n"}, []string{"/auth/callback"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &https.HTTPS{
				Port: 8080, Domains: []string{"svc.example"},
				Auth: &https.Auth{Issuer: "https://id.example", ClientID: "client", ClientAssertion: "spiffe", Paths: []string{"/account/*"}, CallbackPath: tc.callbackPath},
				Impl: &Caddy{Image: "x.io/caddy", ACME: ACME{DNS: &certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}}},
			}
			b, _, err := extend(t, h, service())
			if err != nil {
				t.Fatal(err)
			}
			caddyfile := b.Files[0].Parts[0].Text
			for _, want := range tc.want {
				if !strings.Contains(caddyfile, want) {
					t.Errorf("Caddyfile lacks %q:\n%s", want, caddyfile)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(caddyfile, unwanted) {
					t.Errorf("Caddyfile has %q:\n%s", unwanted, caddyfile)
				}
			}
		})
	}
}

// TestForwardedHeaders checks that the service gets claims and the ID token
// from the plugin alone. The plugin replaces a client's own copies on the
// requests it sees, so the Caddyfile removes them only when some requests skip
// it: otherwise Caddy would remove them after the plugin sets them.
func TestForwardedHeaders(t *testing.T) {
	for _, tc := range []struct {
		name    string
		auth    https.Auth
		removed bool
	}{
		{"every path", https.Auth{}, false},
		{"paths", https.Auth{Paths: []string{"/*"}}, true},
		{"bypass paths", https.Auth{BypassPaths: []string{"/api/*"}}, true},
		{"bypass query", https.Auth{BypassQuery: modules.Ordered{{Key: "key", Value: "v"}}}, true},
		{"touch icon", https.Auth{TouchIcon: "/icon.png"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := tc.auth
			auth.Issuer, auth.ClientID, auth.ClientAssertion = "https://id.example", "client", "spiffe"
			auth.Scopes = []string{"groups", "a"}
			auth.ForwardClaims = map[string]string{"sub": "X-User"}
			auth.ForwardIDToken = "X-Id-Token"
			h := &https.HTTPS{
				Port: 8080, Domains: []string{"svc.example"}, Auth: &auth,
				Impl: &Caddy{Image: "x.io/caddy", ACME: ACME{Internal: &struct{}{}}},
			}
			b, _, err := extend(t, h, service())
			if err != nil {
				t.Fatal(err)
			}
			caddyfile := b.Files[0].Parts[0].Text
			for _, want := range []string{" scope groups a\n", " forward_claim sub X-User\n", " forward_id_token X-Id-Token\n"} {
				if !strings.Contains(caddyfile, want) {
					t.Errorf("Caddyfile lacks %q:\n%s", want, caddyfile)
				}
			}
			for _, header := range []string{"X-User", "X-Id-Token"} {
				if got := strings.Contains(caddyfile, "\n    request_header -"+header+"\n"); got != tc.removed {
					t.Errorf("Caddyfile removes %s = %v, want %v:\n%s", header, got, tc.removed, caddyfile)
				}
			}
		})
	}
}

// TestRefresh checks that expired sessions are renewed only when refresh is
// on, whether or not some requests skip auth.
func TestRefresh(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refresh bool
		bypass  []string
	}{
		{"on", true, nil},
		{"on with bypass paths", true, []string{"/api/*"}},
		{"off", false, nil},
		{"off with bypass paths", false, []string{"/api/*"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &https.HTTPS{
				Port: 8080, Domains: []string{"svc.example"},
				Auth: &https.Auth{Issuer: "https://id.example", ClientID: "client", ClientAssertion: "spiffe", BypassPaths: tc.bypass, Refresh: tc.refresh},
				Impl: &Caddy{Image: "x.io/caddy", ACME: ACME{Internal: &struct{}{}}},
			}
			b, _, err := extend(t, h, service())
			if err != nil {
				t.Fatal(err)
			}
			caddyfile := b.Files[0].Parts[0].Text
			got := false
			for line := range strings.Lines(caddyfile) {
				got = got || strings.TrimSpace(line) == "refresh"
			}
			if got != tc.refresh {
				t.Errorf("refresh directive = %v, want %v:\n%s", got, tc.refresh, caddyfile)
			}
		})
	}
}

// TestSecretHeaders checks that the log filter deletes every header that auth
// names for a secret or the ID token once, by its canonical name, beside the
// usual API key headers, which it deletes without auth too.
func TestSecretHeaders(t *testing.T) {
	secret := modules.Secret{Env: "SECRET"}
	for _, tc := range []struct {
		name string
		auth *https.Auth
		want []string
	}{
		{"no auth", nil, []string{"X-Api-Key", "X-Emby-Token", "X-Mediabrowser-Token"}},
		{"auth", &https.Auth{
			Issuer: "https://id.example", ClientID: "client", ClientAssertion: "spiffe",
			BypassHeaders:  map[string]modules.Secret{"x-client-token": secret, "X-Shared": secret, "x-api-key": secret},
			SetHeaders:     map[string]modules.Secret{"Authorization": secret, "x-shared": secret},
			ForwardIDToken: "X-ID-Token",
		}, []string{"Authorization", "X-Api-Key", "X-Client-Token", "X-Emby-Token", "X-Id-Token", "X-Mediabrowser-Token", "X-Shared"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &https.HTTPS{
				Port: 8080, Domains: []string{"svc.example"}, Auth: tc.auth,
				Impl: &Caddy{Image: "x.io/caddy", ACME: ACME{Internal: &struct{}{}}},
			}
			b, _, err := extend(t, h, service())
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for line := range strings.Lines(b.Files[0].Parts[0].Text) {
				if field, ok := strings.CutPrefix(strings.TrimSpace(line), "request>headers>"); ok {
					got = append(got, strings.TrimSuffix(field, " delete"))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("filtered headers = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBearer checks the pocketid_bearer block, and refusals beside it.
func TestBearer(t *testing.T) {
	bearer := &https.Bearer{
		Issuer: "https://id.example", Resource: "https://mcp.example",
		ClientIDs:     []string{"client-a", "client-b"},
		ForwardClaims: map[string]string{"sub": "X-User", "email": "X-Email"},
	}
	acme := ACME{DNS: &certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "CF_TOKEN"}}}}
	h := &https.HTTPS{Port: 8081, Domains: []string{"mcp.example"}, Bearer: bearer, Impl: &Caddy{Image: "x.io/caddy", ACME: acme}}
	b, _, err := extend(t, h, service())
	if err != nil {
		t.Fatal(err)
	}
	caddyfile := b.Files[0].Parts[0].Text
	want := `mcp.example {
    pocketid_bearer {
        issuer    https://id.example
        resource  https://mcp.example
        client_id client-a client-b
        forward_claim email X-Email
        forward_claim sub X-User
    }
    reverse_proxy localhost:8081
    handle_errors {`
	if !strings.Contains(caddyfile, want) {
		t.Errorf("Caddyfile lacks:\n%s\n\ngot:\n%s", want, caddyfile)
	}
	if strings.Contains(caddyfile, "pocketid_auth") {
		t.Errorf("Caddyfile has pocketid_auth:\n%s", caddyfile)
	}

	for _, tc := range []struct {
		name string
		h    *https.HTTPS
		want string
	}{
		{"auth", &https.HTTPS{Port: 8081, Domains: []string{"mcp.example"}, Bearer: bearer,
			Auth: &https.Auth{Issuer: "https://id.example", ClientID: "c", ClientAssertion: "spiffe"}, Impl: &Caddy{ACME: acme}}, "both auth and bearer"},
		{"routes", &https.HTTPS{Port: 8081, Domains: []string{"mcp.example"}, Bearer: bearer,
			Routes: []https.Route{{Port: 9000, Paths: []string{"/api/*"}}}, Impl: &Caddy{ACME: acme}}, "would bypass bearer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := extend(t, tc.h, service())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
