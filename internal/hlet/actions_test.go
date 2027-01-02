package hlet

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/go-jose/go-jose/v4"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	modhlet "github.com/pdeslaur/hl/modules/hlet"
	"github.com/pdeslaur/hl/pod"
)

const (
	testIssuer   = "https://id.example.com"
	testClientID = "dashboard-client"
)

// fakeIssuer answers requests to testIssuer, without a network.
type fakeIssuer struct {
	key  *rsa.PrivateKey
	down bool
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func (f *fakeIssuer) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.down {
		return nil, errors.New("connection refused")
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.String() {
	case testIssuer + "/.well-known/openid-configuration":
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                testIssuer,
			"jwks_uri":                              testIssuer + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case testIssuer + "/jwks":
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: f.key.Public(), KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	default:
		http.NotFound(w, r)
	}
	return w.Result(), nil
}

// sign returns a token with an admin's claims, changed by change: a nil value
// removes a claim.
func sign(t *testing.T, key *rsa.PrivateKey, change map[string]any) string {
	t.Helper()
	claims := map[string]any{
		"iss":                testIssuer,
		"aud":                []string{testClientID},
		"sub":                "alice-id",
		"exp":                time.Now().Add(time.Hour).Unix(),
		"iat":                time.Now().Unix(),
		"preferred_username": "alice",
		"groups":             []string{"family", "admins"},
	}
	maps.Copy(claims, change)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	jws, err := s.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	token, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// actionUnits is a directory with the units the module renders for radarr,
// which may only be restarted, sonarr, which may also be stopped, and lidarr,
// which may only be stopped. Each has an app, and a one-shot, init.
func actionUnits(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for service, actions := range map[string][]string{"radarr": {"restart"}, "sonarr": {"restart", "stop"}, "lidarr": {"stop"}} {
		b := &bundle.Bundle{}
		mb := modules.NewBuilder(b, service, map[string]string{})
		h := &modhlet.HLet{Actions: actions}
		if err := h.Extend(modules.Service{Name: service}, nil, mb); err != nil {
			t.Fatal(err)
		}
		p := &pod.Pod{Name: service}
		p.Add(&pod.Container{Name: service + "-app"})
		p.Add(&pod.Container{Name: service + "-init", Oneshot: true})
		if err := h.Finish(modules.Service{Name: service}, p, mb); err != nil {
			t.Fatal(err)
		}
		for _, f := range b.Files {
			if path.Dir(f.Path) != "/etc/systemd/system" {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, path.Base(f.Path)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// post asks a for an action, and returns the answer and hlet's log.
func post(t *testing.T, a *Actions, url, token string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	r := httptest.NewRequest("POST", url, nil)
	r = r.WithContext(clog.WithLogger(r.Context(), clog.New(slog.NewJSONHandler(&log, nil))))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	Handler("", nil, a).ServeHTTP(w, r)
	if token != "" && (strings.Contains(log.String(), token) || strings.Contains(w.Body.String(), token)) {
		t.Errorf("the token is in the log or the answer: %s\n%s", log.String(), w.Body)
	}
	return w, log.String()
}

func TestActions(t *testing.T) {
	key := newKey(t)
	token := sign(t, key, nil)
	for _, tc := range []struct {
		name, url string
		err       error
		wantUnit  string
		wantCode  int
		wantLog   string
	}{
		{"restart", "/services/radarr/restart", nil, "hl-restart@radarr.service", http.StatusNoContent, "action done"},
		{"stop", "/services/sonarr/stop", nil, "hl-stop@sonarr.service", http.StatusNoContent, "action done"},
		{"busy", "/services/radarr/restart", ErrBusy, "hl-restart@radarr.service", http.StatusConflict, "the host is busy"},
		{"failed", "/services/radarr/restart", errors.New("it broke"), "hl-restart@radarr.service", http.StatusInternalServerError, "it broke"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var started []string
			a := &Actions{
				Units: actionUnits(t), Issuer: testIssuer, ClientID: testClientID, Claims: map[string]string{"groups": "admins"},
				Client: &http.Client{Transport: &fakeIssuer{key: key}},
				Start: func(_ context.Context, unit string) error {
					started = append(started, unit)
					return tc.err
				},
			}
			w, log := post(t, a, tc.url, token)
			if w.Code != tc.wantCode {
				t.Errorf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body)
			}
			if !slices.Equal(started, []string{tc.wantUnit}) {
				t.Errorf("started %v, want %s", started, tc.wantUnit)
			}
			if tc.err != nil && !strings.Contains(w.Body.String(), tc.err.Error()) {
				t.Errorf("answer = %q, want the reason, %q", w.Body, tc.err)
			}
			lines := strings.Split(strings.TrimSpace(log), "\n")
			if len(lines) != 2 || !strings.Contains(lines[0], "action started") || !strings.Contains(lines[1], tc.wantLog) {
				t.Fatalf("log = %s, want the start, then %q", log, tc.wantLog)
			}
			service, action := path.Base(path.Dir(tc.url)), path.Base(tc.url)
			for _, line := range lines {
				for _, want := range []string{`"user":"alice"`, `"subject":"alice-id"`, `"service":"` + service + `"`, `"action":"` + action + `"`} {
					if !strings.Contains(line, want) {
						t.Errorf("log line %s lacks %s", line, want)
					}
				}
			}
		})
	}
}

// TestContainerRestart checks that a container's restart starts its own unit,
// and that the log names the container.
func TestContainerRestart(t *testing.T) {
	key := newKey(t)
	var started []string
	a := &Actions{
		Units: actionUnits(t), Issuer: testIssuer, ClientID: testClientID, Claims: map[string]string{"groups": "admins"},
		Client: &http.Client{Transport: &fakeIssuer{key: key}},
		Start: func(_ context.Context, unit string) error {
			started = append(started, unit)
			return nil
		},
	}
	w, log := post(t, a, "/services/radarr/containers/radarr-app/restart", sign(t, key, nil))
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204: %s", w.Code, w.Body)
	}
	if want := []string{"hl-restart@radarr:radarr-app.service"}; !slices.Equal(started, want) {
		t.Errorf("started %v, want %v", started, want)
	}
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "action started") || !strings.Contains(lines[1], "action done") {
		t.Fatalf("log = %s, want the start and the end", log)
	}
	for _, line := range lines {
		for _, want := range []string{`"user":"alice"`, `"service":"radarr"`, `"container":"radarr-app"`, `"action":"restart"`} {
			if !strings.Contains(line, want) {
				t.Errorf("log line %s lacks %s", line, want)
			}
		}
	}
}

// TestAdminClaims checks that any claim can tell an admin, as a value or as a
// list with it, and that a token with every claim asked for is accepted.
func TestAdminClaims(t *testing.T) {
	key := newKey(t)
	token := sign(t, key, map[string]any{"hd": "example.com", "https://example.com/roles": []string{"dev", "ops"}})
	for _, tc := range []struct {
		name   string
		claims map[string]string
	}{
		{"a value", map[string]string{"hd": "example.com"}},
		{"a list", map[string]string{"https://example.com/roles": "ops"}},
		{"several", map[string]string{"groups": "admins", "hd": "example.com", "https://example.com/roles": "ops"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Actions{
				Units: actionUnits(t), Issuer: testIssuer, ClientID: testClientID, Claims: tc.claims,
				Client: &http.Client{Transport: &fakeIssuer{key: key}},
				Start:  func(context.Context, string) error { return nil },
			}
			if w, _ := post(t, a, "/services/radarr/restart", token); w.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204: %s", w.Code, w.Body)
			}
		})
	}
}

// TestActionsRefused checks every reason to refuse an action: none starts a
// unit, and each is logged.
func TestActionsRefused(t *testing.T) {
	key := newKey(t)
	const restart = "/services/radarr/restart"
	valid := sign(t, key, nil)
	for _, tc := range []struct {
		name, url, token string
		change           func(*Actions, *fakeIssuer)
		want             string
	}{
		{name: "another service", url: "/services/readarr/restart", token: valid, want: "the spec doesn't allow it"},
		{name: "an action the service doesn't allow", url: "/services/radarr/stop", token: valid, want: "the spec doesn't allow it"},
		{name: "another verb", url: "/services/radarr/start", token: valid, want: "no such action"},
		{name: "a path as name", url: "/services/..%2Fradarr/restart", token: valid, want: "no such action"},
		{name: "a pattern as name", url: "/services/rad*/restart", token: valid, want: "no such action"},
		{name: "an option as name", url: "/services/-radarr/restart", token: valid, want: "no such action"},
		{name: "a newline in the name", url: "/services/radarr%0A/restart", token: valid, want: "no such action"},
		{name: "a container of another service", url: "/services/radarr/containers/sonarr-app/restart", token: valid, want: "run hl apply radarr"},
		{name: "a container the spec doesn't have", url: "/services/radarr/containers/radarr-gone/restart", token: valid, want: "the spec doesn't allow it"},
		{name: "a one-shot container", url: "/services/radarr/containers/radarr-init/restart", token: valid, want: "the spec doesn't allow it"},
		{name: "a container of a service without restart", url: "/services/lidarr/containers/lidarr-app/restart", token: valid, want: "the spec doesn't allow it"},
		{name: "a container as the service", url: "/services/radarr:radarr-app/restart", token: valid, want: "no such action"},
		{name: "a colon in the container's name", url: "/services/radarr/containers/radarr:radarr-app/restart", token: valid, want: "no such container"},
		{name: "a path as the container's name", url: "/services/radarr/containers/..%2Fradarr-app/restart", token: valid, want: "no such container"},
		{name: "a path as the container's service", url: "/services/..%2Fradarr/containers/radarr-app/restart", token: valid, want: "no such container"},
		{name: "a pattern as the container's name", url: "/services/radarr/containers/radarr-*/restart", token: valid, want: "no such container"},
		{name: "a container, without a token", url: "/services/radarr/containers/radarr-app/restart", want: "no token"},
		{name: "a container, not an admin", url: "/services/radarr/containers/radarr-app/restart", token: sign(t, key, map[string]any{"groups": []string{"family"}}), want: "their token's groups claim isn't"},
		{name: "no token", url: restart, want: "no token"},
		{name: "not a token", url: restart, token: "secret", want: "isn't valid"},
		{name: "expired", url: restart, token: sign(t, key, map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}), want: "expired"},
		{name: "another issuer", url: restart, token: sign(t, key, map[string]any{"iss": "https://evil.example.com"}), want: "isn't valid"},
		{name: "signed by another key", url: restart, token: sign(t, newKey(t), nil), want: "isn't valid"},
		{name: "another client", url: restart, token: sign(t, key, map[string]any{"aud": []string{"other"}}), want: "isn't valid"},
		{name: "an access token", url: restart, token: sign(t, key, map[string]any{"aud": []string{testClientID, testIssuer}}), want: "isn't an ID token"},
		{name: "without the claim's value", url: restart, token: sign(t, key, map[string]any{"groups": []string{"family"}}), want: `"user":"alice"`},
		{name: "without the claim", url: restart, token: sign(t, key, map[string]any{"groups": nil}), want: "their token's groups claim isn't"},
		{name: "a claim containing the value", url: restart, token: sign(t, key, map[string]any{"groups": "not admins"}), want: "their token's groups claim isn't"},
		{name: "a claim of another type", url: restart, token: sign(t, key, map[string]any{"groups": map[string]any{"admins": "admins"}}), want: "their token's groups claim isn't"},
		{name: "a list of other types", url: restart, token: sign(t, key, map[string]any{"groups": []any{1, nil, []string{"admins"}}}), want: "their token's groups claim isn't"},
		{name: "one claim of two", url: restart, token: valid, want: "their token's hd claim isn't",
			change: func(a *Actions, _ *fakeIssuer) { a.Claims = map[string]string{"groups": "admins", "hd": "example.com"} }},
		{name: "a name of the wrong type", url: restart, token: sign(t, key, map[string]any{"preferred_username": 1}), want: "wrong type"},
		{name: "issuer down", url: restart, token: valid, want: "can't be asked",
			change: func(_ *Actions, f *fakeIssuer) { f.down = true }},
		{name: "no claims set", url: restart, token: valid, want: "hlet.adminClaims",
			change: func(a *Actions, _ *fakeIssuer) { a.Claims = map[string]string{} }},
		{name: "no client set", url: restart, token: valid, want: "https.auth",
			change: func(a *Actions, _ *fakeIssuer) { a.ClientID = "" }},
		{name: "no issuer set", url: restart, token: valid, want: "https.auth",
			change: func(a *Actions, _ *fakeIssuer) { a.Issuer = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issuer := &fakeIssuer{key: key}
			a := &Actions{
				Units: actionUnits(t), Issuer: testIssuer, ClientID: testClientID, Claims: map[string]string{"groups": "admins"},
				Client: &http.Client{Transport: issuer},
				Start: func(_ context.Context, unit string) error {
					t.Errorf("started %s", unit)
					return nil
				},
			}
			if tc.change != nil {
				tc.change(a, issuer)
			}
			w, log := post(t, a, tc.url, tc.token)
			if w.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403: %s", w.Code, w.Body)
			}
			if !strings.Contains(log, "action refused") || !strings.Contains(log, tc.want) {
				t.Errorf("log = %s, want the refusal with %q", log, tc.want)
			}
		})
	}
}

// TestActionOutlivesRequest checks that a dashboard going away doesn't cancel
// what it asked for.
func TestActionOutlivesRequest(t *testing.T) {
	key := newKey(t)
	ctx, cancel := context.WithCancel(t.Context())
	a := &Actions{
		Units: actionUnits(t), Issuer: testIssuer, ClientID: testClientID, Claims: map[string]string{"groups": "admins"},
		Client: &http.Client{Transport: &fakeIssuer{key: key}},
		Start: func(ctx context.Context, _ string) error {
			cancel()
			if _, ok := ctx.Deadline(); !ok {
				t.Error("the start has no deadline")
			}
			return ctx.Err()
		},
	}
	r := httptest.NewRequestWithContext(ctx, "POST", "/services/radarr/restart", nil)
	r.Header.Set("Authorization", "Bearer "+sign(t, key, nil))
	w := httptest.NewRecorder()
	Handler("", nil, a).ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204: %s", w.Code, w.Body)
	}
}
