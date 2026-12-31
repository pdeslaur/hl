package dashboard

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

const (
	testIssuer = "https://id.example.com"
	testClient = "00000000-0000-4000-8000-000000000007"
	dashURL    = "https://dash.example.com"
)

// fakeIssuer is PocketID, answering the dashboard's requests in memory.
type fakeIssuer struct {
	t *testing.T
	// key signs, and published is the one whose public half it publishes.
	key, published *ecdsa.PrivateKey
	now            *time.Time
	// claims change those of the next ID tokens.
	claims map[string]any
	// refuse is the OAuth error the token endpoint answers, and down fails
	// every request.
	refuse string
	down   bool

	challenge, nonce string
	// issued counts the token responses, and so names their tokens.
	issued int
	// idTokens are those issued.
	idTokens []string
	grants   []url.Values
}

func (f *fakeIssuer) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.down {
		return nil, errors.New("connection refused")
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%[1]s/authorize","token_endpoint":"%[1]s/token","jwks_uri":"%[1]s/keys","id_token_signing_alg_values_supported":["ES256"]}`, testIssuer)
	case "/keys":
		(&oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: f.published.Public(), KeyID: "k", Algorithm: oidc.ES256}}}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/keys", nil))
	case "/token":
		f.token(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return w.Result(), nil
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		f.t.Error(err)
	}
	f.grants = append(f.grants, r.PostForm)
	if got := r.PostForm.Get("client_assertion"); got != "svid for "+testIssuer {
		f.t.Errorf("client_assertion = %q, want the JWT-SVID for the issuer", got)
	}
	refuse := f.refuse
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
			refuse = "invalid_grant"
		}
	case "refresh_token":
		if r.PostForm.Get("refresh_token") != fmt.Sprintf("refresh-%d", f.issued) {
			refuse = "invalid_grant"
		}
	}
	if refuse != "" {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":%q}`, refuse)
		return
	}
	f.issued++
	claims := map[string]any{"iss": testIssuer, "aud": testClient, "sub": "u1", "name": "Alice", "nonce": f.nonce,
		"iat": f.now.Unix(), "exp": f.now.Add(time.Hour).Unix()}
	maps.Copy(claims, f.claims)
	b, err := json.Marshal(claims)
	if err != nil {
		f.t.Error(err)
	}
	idToken := oidctest.SignIDToken(f.key, "k", oidc.ES256, string(b))
	f.idTokens = append(f.idTokens, idToken)
	if err := json.NewEncoder(w).Encode(map[string]any{
		"id_token": idToken, "access_token": fmt.Sprintf("access-%d", f.issued),
		"refresh_token": fmt.Sprintf("refresh-%d", f.issued), "expires_in": 3600,
	}); err != nil {
		f.t.Error(err)
	}
}

// browser is a browser on a dashboard signing users in. It keeps cookies, but
// doesn't follow redirects.
type browser struct {
	t       *testing.T
	h       http.Handler
	signIn  *SignIn
	issuer  *fakeIssuer
	now     *time.Time
	logs    *strings.Builder
	cookies map[string]string
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := t0
	b := &browser{t: t, now: &now, logs: &strings.Builder{}, cookies: map[string]string{}}
	b.issuer = &fakeIssuer{t: t, key: key, published: key, now: &now}
	b.signIn = &SignIn{
		Auth:      SpecAuth{Issuer: testIssuer, ClientID: testClient},
		Assertion: func(_ context.Context, audience string) (string, error) { return "svid for " + audience, nil },
		Client:    &http.Client{Transport: b.issuer},
		Now:       func() time.Time { return now },
	}
	s := &Server{Spec: testSpec(), Reporter: &fakeReporter{}, Now: b.signIn.Now, SignIn: b.signIn}
	if b.h, err = s.Handler(); err != nil {
		t.Fatal(err)
	}
	return b
}

// do sends a request with headers, name then value. It fails the test if a
// token reaches the browser or the logs.
func (b *browser) do(method, target string, headers ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	ctx := clog.WithLogger(b.t.Context(), clog.New(slog.NewJSONHandler(b.logs, nil)))
	r := httptest.NewRequestWithContext(ctx, method, target, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	for name, value := range b.cookies {
		r.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || !strings.HasPrefix(c.Name, "__Host-") {
			b.t.Errorf("cookie %s lacks an attribute: %s", c.Name, c)
		}
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	for _, secret := range append([]string{"access-", "refresh-", "svid for"}, b.issuer.idTokens...) {
		if strings.Contains(fmt.Sprint(w.Header(), w.Body), secret) {
			b.t.Errorf("%s %s sends the browser a token", method, target)
		}
		if strings.Contains(b.logs.String(), secret) {
			b.t.Errorf("%s %s logs a token: %s", method, target, b.logs)
		}
	}
	return w
}

// authorize asks for path, checks that it goes to the issuer, and returns the
// state it sent.
func (b *browser) authorize(path string) string {
	b.t.Helper()
	w := b.do(http.MethodGet, dashURL+path)
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		b.t.Fatal(err)
	}
	if w.Code != http.StatusFound || u.Host != "id.example.com" || u.Path != "/authorize" {
		b.t.Fatalf("GET %s = %d to %q, want a redirect to the issuer", path, w.Code, u)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"response_type": "code", "client_id": testClient, "redirect_uri": dashURL + "/auth/callback",
		"scope": "openid profile groups offline_access", "code_challenge_method": "S256",
	} {
		if got := q.Get(k); got != want {
			b.t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	b.issuer.challenge, b.issuer.nonce = q.Get("code_challenge"), q.Get("nonce")
	return q.Get("state")
}

func (b *browser) callback(state string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.do(http.MethodGet, dashURL+"/auth/callback?code=c&state="+url.QueryEscape(state), "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate")
}

func (b *browser) signInTo(path string) {
	b.t.Helper()
	w := b.callback(b.authorize(path))
	if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != path {
		b.t.Fatalf("callback = %d to %q, want a redirect to %s\n%s", w.Code, got, path, b.logs)
	}
}

// status checks that GET path answers want.
func (b *browser) status(path string, want int, headers ...string) string {
	b.t.Helper()
	w := b.do(http.MethodGet, dashURL+path, headers...)
	if w.Code != want {
		b.t.Fatalf("GET %s = %d, want %d\n%s", path, w.Code, want, b.logs)
	}
	return w.Body.String()
}

func TestSignIn(t *testing.T) {
	b := newBrowser(t)
	for _, path := range []string{"/", "/hosts/pi01", "/services/web", "/nope"} {
		b.authorize(path)
	}
	b.status("/static/style.css", http.StatusOK)

	b.signInTo("/services/web?tab=1")
	for _, path := range []string{"/", "/hosts/pi01", "/services/web"} {
		body := b.status(path, http.StatusOK)
		if !strings.Contains(body, "Signed in as Alice") || !strings.Contains(body, `action="/auth/logout"`) {
			t.Errorf("GET %s lacks who is signed in, or the sign-out", path)
		}
	}
	id := b.cookies[sessionCookie]
	if got := b.signIn.sessions[id].access; got != "access-1" {
		t.Errorf("the session's access token = %q, want access-1", got)
	}

	// Another site can't sign the user out.
	if w := b.do(http.MethodPost, dashURL+"/auth/logout", "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
		t.Errorf("cross-site sign-out = %d, want 403", w.Code)
	}
	b.status("/", http.StatusOK)

	if w := b.do(http.MethodPost, dashURL+"/auth/logout", "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusSeeOther {
		t.Errorf("sign-out = %d, want 303", w.Code)
	}
	// Signed out, a page waits for a click, in every tab.
	if body := b.status("/", http.StatusUnauthorized); !strings.Contains(body, `href="/auth/login"`) {
		t.Errorf("the signed-out page has no sign-in link:\n%s", body)
	}
	b.status("/", http.StatusUnauthorized, "X-Up-Version", "3.15.0")
	b.cookies[sessionCookie] = id
	b.authorize("/")
	b.authorize("/auth/login")
}

func TestWithoutSignIn(t *testing.T) {
	h, err := (&Server{Spec: testSpec(), Reporter: &fakeReporter{}, Now: func() time.Time { return t0 }}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/auth/logout") || len(w.Result().Cookies()) != 0 {
		t.Errorf("GET / = %d, with cookies %v, want the page without a sign-out", w.Code, w.Result().Cookies())
	}
}

// A tab's sign-in doesn't undo another's.
func TestSignInFromTwoTabs(t *testing.T) {
	b := newBrowser(t)
	first := b.authorize("/")
	challenge, nonce := b.issuer.challenge, b.issuer.nonce
	b.signInTo("/hosts/pi01")
	b.issuer.challenge, b.issuer.nonce = challenge, nonce
	if w := b.callback(first); w.Code != http.StatusSeeOther {
		t.Errorf("the first tab's callback = %d, want 303", w.Code)
	}
	if n := len(b.signIn.sessions); n != 1 {
		t.Errorf("%d sessions, want the last one alone", n)
	}
}

func TestSignInRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		// change changes the browser or the issuer once signing in, and
		// returns the state the browser comes back with.
		change func(b *browser, state string) string
		want   int
	}{
		{"wrong state", func(_ *browser, _ string) string { return "other" }, http.StatusBadRequest},
		{"no state", func(_ *browser, _ string) string { return "" }, http.StatusBadRequest},
		{"another browser", func(b *browser, state string) string { clear(b.cookies); return state }, http.StatusBadRequest},
		{"wrong nonce", func(b *browser, state string) string { b.issuer.nonce = "other"; return state }, http.StatusBadGateway},
		{"no nonce", func(b *browser, state string) string { b.issuer.nonce = ""; return state }, http.StatusBadGateway},
		{"another client's ID token", func(b *browser, state string) string {
			b.issuer.claims = map[string]any{"aud": "other"}
			return state
		}, http.StatusBadGateway},
		{"another issuer's ID token", func(b *browser, state string) string {
			b.issuer.claims = map[string]any{"iss": "https://other.example.com"}
			return state
		}, http.StatusBadGateway},
		{"expired ID token", func(b *browser, state string) string {
			b.issuer.claims = map[string]any{"exp": t0.Add(-time.Minute).Unix()}
			return state
		}, http.StatusBadGateway},
		{"another key's signature", func(b *browser, state string) string {
			b.issuer.published = newBrowser(b.t).issuer.key
			return state
		}, http.StatusBadGateway},
		{"wrong code verifier", func(b *browser, state string) string { b.issuer.challenge = "other"; return state }, http.StatusBadGateway},
		{"no JWT-SVID", func(b *browser, state string) string {
			b.signIn.Assertion = func(context.Context, string) (string, error) { return "", errors.New("no agent") }
			return state
		}, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBrowser(t)
			state := tc.change(b, b.authorize("/"))
			if w := b.callback(state); w.Code != tc.want {
				t.Errorf("callback = %d, want %d\n%s", w.Code, tc.want, b.logs)
			}
			if b.cookies[sessionCookie] != "" || len(b.signIn.sessions) != 0 {
				t.Error("the refused sign-in made a session")
			}
			b.authorize("/")
		})
	}

	t.Run("by the issuer", func(t *testing.T) {
		b := newBrowser(t)
		w := b.do(http.MethodGet, dashURL+"/auth/callback?error=%3Cb%3E&state="+b.authorize("/"))
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "<b>") {
			t.Errorf("callback = %d, want 403 and the error escaped:\n%s", w.Code, w.Body)
		}
	})
}

func TestSessionRenewed(t *testing.T) {
	b := newBrowser(t)
	b.signInTo("/")
	*b.now = b.now.Add(50 * time.Minute)
	b.status("/", http.StatusOK)
	if n := len(b.issuer.grants); n != 1 {
		t.Errorf("%d token requests, want the sign-in's alone", n)
	}

	// The issuer needn't repeat the nonce. The user's new name shows.
	*b.now = b.now.Add(20 * time.Minute)
	b.issuer.nonce, b.issuer.claims = "", map[string]any{"name": "Alice B."}
	if body := b.status("/", http.StatusOK, "X-Up-Version", "3.15.0"); !strings.Contains(body, "Signed in as Alice B.") {
		t.Error("the renewed page lacks the user's new name")
	}
	if got := b.signIn.sessions[b.cookies[sessionCookie]].access; got != "access-2" {
		t.Errorf("the renewed access token = %q, want access-2", got)
	}

	// The session outlives an issuer that's down, but isn't served meanwhile.
	*b.now = b.now.Add(2 * time.Hour)
	b.issuer.down = true
	b.status("/", http.StatusServiceUnavailable)
	b.status("/", http.StatusUnauthorized, "X-Up-Version", "3.15.0")
	b.issuer.down = false
	b.status("/", http.StatusOK)

	// It is served until its token expires.
	*b.now = b.now.Add(time.Hour - renewBefore/2)
	b.issuer.down = true
	b.status("/", http.StatusOK)
}

func TestSessionEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(b *browser)
	}{
		{"too old", func(b *browser) { *b.now = b.now.Add(sessionAge) }},
		{"refused by the issuer", func(b *browser) { *b.now = b.now.Add(2 * time.Hour); b.issuer.refuse = "invalid_grant" }},
		{"user no longer allowed", func(b *browser) { *b.now = b.now.Add(2 * time.Hour); b.issuer.refuse = "access_denied" }},
		{"another user's token", func(b *browser) {
			*b.now = b.now.Add(2 * time.Hour)
			b.issuer.claims = map[string]any{"sub": "u2"}
		}},
		{"dashboard restarted", func(b *browser) { b.signIn.sessions = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBrowser(t)
			b.signInTo("/")
			tc.end(b)
			// A background request can't follow a redirect to the issuer.
			b.status("/", http.StatusUnauthorized, "X-Up-Version", "3.15.0")
			b.status("/", http.StatusUnauthorized, "Sec-Fetch-Mode", "cors")
			if len(b.signIn.sessions) != 0 {
				t.Error("the session is still held")
			}
			b.authorize("/")
		})
	}
}

func TestIssuerDown(t *testing.T) {
	b := newBrowser(t)
	b.issuer.down = true
	b.status("/", http.StatusServiceUnavailable)
	b.issuer.down = false
	b.signInTo("/")
}

func TestSessionsLimited(t *testing.T) {
	now := t0
	s := &SignIn{Now: func() time.Time { return now }}
	first := s.add(&session{expires: now.Add(time.Hour)})
	expired := s.add(&session{expires: now.Add(time.Minute)})
	now = now.Add(2 * time.Minute)
	for range maxSessions - 1 {
		s.add(&session{expires: now.Add(2 * time.Hour)})
	}
	if s.sessions[expired] != nil {
		t.Error("an expired session is still held")
	}
	if s.sessions[first] == nil || len(s.sessions) != maxSessions {
		t.Fatalf("%d sessions, want %d with the first", len(s.sessions), maxSessions)
	}
	last := s.add(&session{expires: now.Add(2 * time.Hour)})
	if s.sessions[first] != nil || s.sessions[last] == nil || len(s.sessions) != maxSessions {
		t.Errorf("%d sessions, want %d, the oldest replaced by the last", len(s.sessions), maxSessions)
	}
}

func TestLocalPath(t *testing.T) {
	for to, want := range map[string]string{
		"/": "/", "/services/web?a=b": "/services/web?a=b", "": "/", "web": "/",
		"//other.example.com": "/", `/\other.example.com`: "/", "https://other.example.com/": "/", "/\t/other.example.com": "/",
	} {
		if got := localPath(to); got != want {
			t.Errorf("localPath(%q) = %q, want %q", to, got, want)
		}
	}
}
