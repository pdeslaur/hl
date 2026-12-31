package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	// callbackPath is where the issuer returns the browser: caddy-pocketid's
	// default, so a client made for Caddy's sign-in works as it is.
	callbackPath = "/auth/callback"

	// The __Host- prefix has browsers take the cookies over HTTPS alone, from
	// this host and not a sibling domain.
	sessionCookie = "__Host-hl-session"
	// loginCookie is followed by the sign-in's state, so that several tabs can
	// sign in at once.
	loginCookie = "__Host-hl-login-"
	// signedOut is the session cookie's value once the user signs out: pages
	// then wait for a click, as the issuer may sign the user in again unasked.
	signedOut = "signed-out"

	// sessionAge is how long a session lasts, however much it's used.
	sessionAge = 7 * 24 * time.Hour
	// maxSessions bounds the memory they take. The oldest go first.
	maxSessions = 1000
	// loginAge is how long the user has to sign in at the issuer.
	loginAge = time.Hour
	// renewBefore is how long before it expires an access token is renewed.
	renewBefore = time.Minute
	// renewTimeout bounds renewing one.
	renewTimeout = 20 * time.Second
	// maxReturn is the longest path a sign-in returns to: a cookie holds it.
	maxReturn = 1024
)

// SignIn signs the dashboard's users in with the lab's issuer, PocketID, in the
// authorization code flow with PKCE. Sessions are kept in memory, with their
// tokens: the browser gets only a random ID, and a restart signs users in again.
type SignIn struct {
	Auth SpecAuth
	// Assertion returns the dashboard's JWT-SVID for audience, its credential
	// at the issuer.
	Assertion func(ctx context.Context, audience string) (string, error)
	// Client reaches the issuer.
	Client *http.Client
	Now    func() time.Time

	tmpl *template.Template

	mu       sync.Mutex
	provider *oidc.Provider
	sessions map[string]*session
}

// session is a signed-in user's.
type session struct {
	expires time.Time

	// mu is held while renewing: the issuer takes a refresh token once.
	mu            sync.Mutex
	user          identity
	access        string
	accessExpires time.Time
	refresh       string
}

// login is a sign-in under way, which its cookie holds.
type login struct {
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	// Return is the page the user asked for.
	Return string `json:"return"`
}

// userKey is the context key of the signed-in user's name.
type userKey struct{}

// signedIn returns the name of the user a request's context is signed in as, or
// "" without sign-in.
func signedIn(ctx context.Context) string {
	name, _ := ctx.Value(userKey{}).(string)
	return name
}

// handler serves pages to signed-in users alone, and the sign-in itself.
func (s *SignIn) handler(t *template.Template, pages http.Handler) http.Handler {
	s.tmpl = t
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+callbackPath, s.callback)
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) { s.start(w, r, "/") })
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.guard(w, r, pages) })
	h := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// guard serves pages with a session, and signs the user in without one.
func (s *SignIn) guard(w http.ResponseWriter, r *http.Request, pages http.Handler) {
	name, err := s.user(r)
	switch {
	case name != "":
		pages.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, name)))
	case !navigation(r):
		// Only a page can go to the issuer: app.js loads one on a 401.
		http.Error(w, "not signed in", http.StatusUnauthorized)
	case err != nil:
		s.unavailable(w, r, err)
	case cookieValue(r, sessionCookie) == signedOut:
		s.notice(w, r, http.StatusUnauthorized, "Signed out", "You're signed out of the dashboard, but maybe not of PocketID.", "Sign in")
	default:
		s.start(w, r, r.URL.RequestURI())
	}
}

// navigation reports whether r is the browser loading a page, rather than
// Unpoly or a page's subresource.
func navigation(r *http.Request) bool {
	mode := r.Header.Get("Sec-Fetch-Mode")
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		r.Header.Get("X-Up-Version") == "" && (mode == "" || mode == "navigate")
}

// user returns the name of r's user, renewing the session's tokens when due, or
// "" without a session. The error says why a session can't be used for now.
func (s *SignIn) user(r *http.Request) (string, error) {
	id := cookieValue(r, sessionCookie)
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		return "", nil
	}
	if !s.Now().Before(sess.expires) {
		s.end(id)
		return "", nil
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if err := s.renew(r.Context(), sess); errors.Is(err, errRejected) {
		clog.FromContext(r.Context()).Info("session ended", "user", sess.user.name, "error", err)
		s.end(id)
		return "", nil
	} else if err != nil {
		return "", err
	}
	return sess.user.name, nil
}

// renew renews sess's tokens once its access token is about to expire. The
// issuer checks again that the user is allowed the dashboard. sess.mu is held.
func (s *SignIn) renew(ctx context.Context, sess *session) error {
	now := s.Now()
	if now.Before(sess.accessExpires.Add(-renewBefore)) {
		return nil
	}
	valid := now.Before(sess.accessExpires)
	if sess.refresh == "" {
		if valid {
			return nil
		}
		return errRejected
	}
	// A browser going away mustn't lose the new refresh token: the issuer
	// refuses the old one from then on.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewTimeout)
	defer cancel()
	t, err := s.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {sess.refresh}})
	if err != nil {
		if valid && !errors.Is(err, errRejected) {
			clog.FromContext(ctx).Warn("renewing a session, which is still valid", "error", err)
			return nil
		}
		return err
	}
	user := sess.user
	if t.ID != "" {
		u, err := s.verify(ctx, t.ID, "")
		if err != nil {
			return errors.Join(errRejected, err)
		}
		if u.subject != user.subject {
			return errors.Join(errRejected, errors.New("the renewed ID token is another user's"))
		}
		user = *u
	}
	if t.Refresh == "" {
		t.Refresh = sess.refresh
	}
	sess.set(user, t, now)
	return nil
}

// set stores what the issuer answered at now.
func (sess *session) set(user identity, t *tokens, now time.Time) {
	sess.user, sess.access, sess.refresh = user, t.Access, t.Refresh
	sess.accessExpires = user.expires
	if t.ExpiresIn > 0 {
		sess.accessExpires = now.Add(time.Duration(t.ExpiresIn) * time.Second)
	}
}

// add keeps sess, and returns its ID.
func (s *SignIn) add(sess *session) string {
	id := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]*session{}
	}
	now := s.Now()
	oldest := ""
	for k, v := range s.sessions {
		if !now.Before(v.expires) {
			delete(s.sessions, k)
		} else if oldest == "" || v.expires.Before(s.sessions[oldest].expires) {
			oldest = k
		}
	}
	if len(s.sessions) >= maxSessions {
		delete(s.sessions, oldest)
	}
	s.sessions[id] = sess
	return id
}

// end forgets the session id, and its tokens.
func (s *SignIn) end(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
}

// start sends the browser to the issuer, to come back to the page to.
func (s *SignIn) start(w http.ResponseWriter, r *http.Request, to string) {
	p, err := s.discover(r.Context())
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	u, err := url.Parse(p.Endpoint().AuthURL)
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	if len(to) > maxReturn {
		to = "/"
	}
	// PKCE's verifier takes at least 43 characters.
	state, l := rand.Text(), login{Nonce: rand.Text(), Verifier: rand.Text() + rand.Text(), Return: to}
	value, err := json.Marshal(l)
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	challenge := sha256.Sum256([]byte(l.Verifier))
	q := u.Query()
	for k, v := range map[string]string{
		"response_type":         "code",
		"client_id":             s.Auth.ClientID,
		"redirect_uri":          callbackURL(r),
		"scope":                 scopes,
		"state":                 state,
		"nonce":                 l.Nonce,
		"code_challenge":        base64.RawURLEncoding.EncodeToString(challenge[:]),
		"code_challenge_method": "S256",
	} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	setCookie(w, loginCookie+state, base64.RawURLEncoding.EncodeToString(value), loginAge)
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// callback finishes a sign-in this browser started, and returns it to the page
// it was for.
func (s *SignIn) callback(w http.ResponseWriter, r *http.Request) {
	log := clog.FromContext(r.Context())
	q := r.URL.Query()
	name := loginCookie + q.Get("state")
	var l login
	b, err := base64.RawURLEncoding.DecodeString(cookieValue(r, name))
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err != nil || l.Nonce == "" || l.Verifier == "" {
		s.notice(w, r, http.StatusBadRequest, "Sign-in expired", "This sign-in took too long, or started in another browser.", "Try again")
		return
	}
	setCookie(w, name, "", -1)
	if code := q.Get("error"); code != "" {
		log.Warn("the issuer refused a sign-in", "error", code, "description", q.Get("error_description"))
		s.notice(w, r, http.StatusForbidden, "Not signed in", "PocketID refused the sign-in: "+code+".", "Try again")
		return
	}
	t, err := s.exchange(r.Context(), url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {q.Get("code")},
		"code_verifier": {l.Verifier},
		"redirect_uri":  {callbackURL(r)},
	})
	var user *identity
	if err == nil {
		user, err = s.verify(r.Context(), t.ID, l.Nonce)
	}
	if err != nil {
		log.Error("signing in", "error", err)
		s.notice(w, r, http.StatusBadGateway, "Not signed in", "The sign-in failed. The dashboard's log says why.", "Try again")
		return
	}
	now := s.Now()
	sess := &session{expires: now.Add(sessionAge)}
	sess.set(*user, t, now)
	s.end(cookieValue(r, sessionCookie))
	setCookie(w, sessionCookie, s.add(sess), sessionAge)
	log.Info("signed in", "user", user.name, "subject", user.subject)
	http.Redirect(w, r, localPath(l.Return), http.StatusSeeOther)
}

// logout forgets the session. It doesn't end the issuer's own: that takes the
// ID token, which would go through the browser.
func (s *SignIn) logout(w http.ResponseWriter, r *http.Request) {
	s.end(cookieValue(r, sessionCookie))
	setCookie(w, sessionCookie, signedOut, 0)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// unavailable says that the issuer can't be reached, and has the browser retry.
func (s *SignIn) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	clog.FromContext(r.Context()).Error("sign-in unavailable", "error", err)
	w.Header().Set("Refresh", "10")
	s.notice(w, r, http.StatusServiceUnavailable, "Can't sign you in", "PocketID can't be reached. This page retries every 10 seconds.", "Try again")
}

// notice serves a page of the sign-in's own, whose button signs in.
func (s *SignIn) notice(w http.ResponseWriter, r *http.Request, status int, title, text, button string) {
	var page strings.Builder
	if err := s.tmpl.ExecuteTemplate(&page, "signin.html", map[string]string{"Title": title, "Text": text, "Button": button}); err != nil {
		clog.FromContext(r.Context()).Error("rendering", "page", "signin.html", "error", err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, page.String())
}

// callbackURL is the callback on the domain r is for. Caddy passes on requests
// for the service's domains alone, and the issuer knows the client's callbacks.
func callbackURL(r *http.Request) string { return "https://" + r.Host + callbackPath }

// localPath returns to if it's a path of this site, and "/" otherwise: browsers
// take //host and /\host for another one.
func localPath(to string) string {
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.HasPrefix(to, `/\`) {
		return "/"
	}
	return to
}

// setCookie sets a cookie scripts can't read, for age: until the browser closes
// when it's 0, and not at all when it's negative.
func setCookie(w http.ResponseWriter, name, value string, age time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(age / time.Second)}
	if age < 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// cookieValue returns the value of r's cookie name, or "" without it.
func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
