package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdeslaur/hl/internal/svidtest"
	"github.com/pdeslaur/hl/internal/wire"
)

// asked is an action an Actor was asked for.
type asked struct{ host, service, container, action, token string }

// fakeActor answers each action once finish is closed, or at once without it.
type fakeActor struct {
	finish chan struct{}
	ended  time.Time
	err    error

	mu    sync.Mutex
	asked []asked
}

func (f *fakeActor) Act(_ context.Context, host, service, container, action, token string) (time.Time, error) {
	f.mu.Lock()
	f.asked = append(f.asked, asked{host, service, container, action, token})
	f.mu.Unlock()
	if f.finish != nil {
		<-f.finish
	}
	return f.ended, f.err
}

// stateReporter reports web on pi01, running or stopped.
type stateReporter struct {
	mu      sync.Mutex
	taken   time.Time
	stopped bool
}

func (s *stateReporter) set(taken time.Time, stopped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taken, s.stopped = taken, stopped
}

func (s *stateReporter) Report(_ context.Context, host string) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	web := healthyWeb()
	if s.stopped {
		web.Units[0].Active = "inactive"
	}
	return Report{Snapshot: &wire.Snapshot{Taken: s.taken, Services: map[string]wire.ServiceSnapshot{"web": web}}}
}

// testToken returns an ID token with claims, whose signature is no one's.
func testToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	b, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return "e30." + base64.RawURLEncoding.EncodeToString(b) + ".c2ln"
}

// actionServer returns the handler of a dashboard whose admins are in the
// group admins, and whose spec allows restarting and stopping web.
func actionServer(t *testing.T, a Actor, r Reporter) (*Server, http.Handler) {
	t.Helper()
	spec := testSpec()
	web := spec.Services["web"]
	web.Actions = []string{"restart", "stop"}
	spec.Services["web"] = web
	spec.AdminClaims = map[string]string{"groups": "admins"}
	s := &Server{Spec: spec, Reporter: r, Actor: a, Now: func() time.Time { return t0 },
		UserHeader: "X-Remote-User", LogoutPath: "/logout", TokenHeader: "X-Id-Token"}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

// send sends a request with an ID token, unless it's "", and headers in pairs.
func send(h http.Handler, method, path, token string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Remote-User", "alice")
	if token != "" {
		req.Header.Set("X-Id-Token", token)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func checkPage(t *testing.T, h http.Handler, path, token string, want, unwanted []string) {
	t.Helper()
	body := send(h, http.MethodGet, path, token).Body.String()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("GET %s lacks %q", path, w)
		}
	}
	for _, u := range unwanted {
		if strings.Contains(body, u) {
			t.Errorf("GET %s has %q", path, u)
		}
	}
}

const (
	restartForm = `action="/services/web/restart"`
	stopForm    = `action="/services/web/stop"`
	// containerForm starts the form of any of web's containers.
	containerForm = `action="/services/web/containers/`
	appForm       = containerForm + `web-app/restart"`
	proxyForm     = containerForm + `web-proxy/restart"`
)

// TestActionSucceeds follows an admin's actions from the click to the new
// state: the page shows progress until a snapshot taken since the end.
func TestActionSucceeds(t *testing.T) {
	for _, tc := range []struct {
		name, action    string
		stopped         bool
		button          string
		progress, after string
	}{
		{"restart", "restart", false, ">Restart</button>", "Restarting…", "state-running"},
		{"start", "restart", true, ">Start</button>", "Starting…", "state-running"},
		{"stop", "stop", false, ">Stop</button>", "Stopping…", "state-stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				token := testToken(t, map[string]any{"groups": []string{"family", "admins"}})
				a := &fakeActor{finish: make(chan struct{}), ended: t0.Add(time.Minute)}
				r := &stateReporter{taken: t0, stopped: tc.stopped}
				_, h := actionServer(t, a, r)
				checkPage(t, h, "/services/web", token, []string{tc.button, `up-interval="10000"`}, []string{"View-only", tc.progress})

				path := "/services/web/" + tc.action
				rec := send(h, http.MethodPost, path, token, "Sec-Fetch-Site", "same-origin")
				if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/services/web" {
					t.Fatalf("POST %s = %d to %q, want 303 to the service's page", path, rec.Code, rec.Header().Get("Location"))
				}
				synctest.Wait()
				// A second click while it runs asks for nothing more.
				send(h, http.MethodPost, path, token)
				synctest.Wait()
				running := []string{tc.progress, `up-interval="2000"`}
				for _, page := range []string{"/", "/hosts/pi01", "/services/web"} {
					checkPage(t, h, page, token, running, []string{restartForm, stopForm})
				}

				// It ended, but the host's snapshot is still the old one.
				close(a.finish)
				time.Sleep(5 * time.Second)
				synctest.Wait()
				checkPage(t, h, "/services/web", token, running, nil)

				r.set(t0.Add(time.Minute), tc.action == "stop")
				time.Sleep(2 * time.Second)
				synctest.Wait()
				checkPage(t, h, "/services/web", token, []string{tc.after}, []string{tc.progress, "not done"})
				if want := (asked{"pi01", "web", "", tc.action, token}); len(a.asked) != 1 || a.asked[0] != want {
					t.Errorf("asked for %+v, want %+v alone", a.asked, want)
				}
			})
		})
	}
}

// Without a new snapshot, the page doesn't show progress forever.
func TestActionWithoutSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := testToken(t, map[string]any{"groups": "admins"})
		_, h := actionServer(t, &fakeActor{ended: t0.Add(time.Minute)}, &stateReporter{taken: t0})
		send(h, http.MethodPost, "/services/web/restart", token)
		time.Sleep(snapshotTimeout + time.Second)
		synctest.Wait()
		checkPage(t, h, "/services/web", token, []string{restartForm}, []string{"Restarting…"})
	})
}

// TestActionFails checks that the pages say why an action wasn't done, next to
// the service, across refreshes, until the next action or an hour later.
func TestActionFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := testToken(t, map[string]any{"groups": "admins"})
		a := &fakeActor{err: errors.New("the host is <busy>")}
		s, h := actionServer(t, a, &stateReporter{taken: t0})
		send(h, http.MethodPost, "/services/web/restart", token)
		synctest.Wait()
		const failure = "Restart not done, just now: the host is &lt;busy&gt;"
		for range 2 {
			for _, page := range []string{"/", "/hosts/pi01", "/services/web"} {
				checkPage(t, h, page, token, []string{failure, restartForm, stopForm}, []string{"Restarting…"})
			}
		}

		s.Now = func() time.Time { return t0.Add(failureKept + time.Second) }
		checkPage(t, h, "/services/web", token, nil, []string{"not done"})

		s.Now = func() time.Time { return t0 }
		a.finish = make(chan struct{})
		send(h, http.MethodPost, "/services/web/stop", token)
		synctest.Wait()
		checkPage(t, h, "/services/web", token, []string{"Stopping…"}, []string{"not done"})
		close(a.finish)
	})
}

// TestContainerRestarts follows the restart of one container: its row alone
// shows progress, every other button of the service is disabled, and a second
// action isn't started.
func TestContainerRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := testToken(t, map[string]any{"groups": "admins"})
		a := &fakeActor{finish: make(chan struct{}), ended: t0.Add(time.Minute)}
		r := &stateReporter{taken: t0}
		_, h := actionServer(t, a, r)
		checkPage(t, h, "/services/web", token, []string{appForm, proxyForm, `aria-label="Restart web-app">Restart<`}, []string{"Restarting…", "web-migrate/restart"})

		rec := send(h, http.MethodPost, "/services/web/containers/web-app/restart", token, "Sec-Fetch-Site", "same-origin")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/services/web" {
			t.Fatalf("POST = %d to %q, want 303 to the service's page", rec.Code, rec.Header().Get("Location"))
		}
		synctest.Wait()
		send(h, http.MethodPost, "/services/web/containers/web-proxy/restart", token)
		send(h, http.MethodPost, "/services/web/restart", token)
		synctest.Wait()
		checkPage(t, h, "/services/web", token,
			[]string{
				`disabled aria-busy="true" aria-label="Restarting… web-app">Restarting…<`,
				`disabled aria-label="Restart web-proxy">Restart<`,
				`class="btn" disabled>Restart<`, `class="btn btn-quiet" disabled>Stop<`, `up-interval="2000"`,
			},
			[]string{containerForm, restartForm, stopForm})
		for _, page := range []string{"/", "/hosts/pi01"} {
			checkPage(t, h, page, token, []string{`class="btn" disabled>Restart<`}, []string{"Restarting…", restartForm, stopForm})
		}

		// It ended, but the host's snapshot is still the old one.
		close(a.finish)
		time.Sleep(5 * time.Second)
		synctest.Wait()
		checkPage(t, h, "/services/web", token, []string{"Restarting…"}, nil)

		r.set(t0.Add(time.Minute), false)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		checkPage(t, h, "/services/web", token, []string{appForm, proxyForm, restartForm}, []string{"Restarting…", "not done"})
		if want := (asked{"pi01", "web", "web-app", "restart", token}); len(a.asked) != 1 || a.asked[0] != want {
			t.Errorf("asked for %+v, want %+v alone", a.asked, want)
		}
	})
}

// A container's failed restart names it, and gives the buttons back.
func TestContainerRestartFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := testToken(t, map[string]any{"groups": "admins"})
		_, h := actionServer(t, &fakeActor{err: errors.New("the host is busy")}, &stateReporter{taken: t0})
		send(h, http.MethodPost, "/services/web/containers/web-app/restart", token)
		synctest.Wait()
		for _, page := range []string{"/", "/hosts/pi01", "/services/web"} {
			checkPage(t, h, page, token, []string{"Restart of web-app not done, just now: the host is busy", restartForm}, []string{"Restarting…"})
		}
		checkPage(t, h, "/services/web", token, []string{appForm}, nil)
	})
}

// While the whole service restarts, its containers' buttons are disabled.
func TestContainerButtonsWhileServiceRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := testToken(t, map[string]any{"groups": "admins"})
		a := &fakeActor{finish: make(chan struct{})}
		_, h := actionServer(t, a, &stateReporter{taken: t0})
		send(h, http.MethodPost, "/services/web/restart", token)
		synctest.Wait()
		checkPage(t, h, "/services/web", token, []string{`disabled aria-label="Restart web-app">Restart<`}, []string{containerForm, `aria-label="Restarting…`})
		close(a.finish)
	})
}

// A stopped service's containers have no button, and asking anyway would start
// the service, so it's refused.
func TestContainerOfStoppedService(t *testing.T) {
	token := testToken(t, map[string]any{"groups": "admins"})
	a := &fakeActor{}
	_, h := actionServer(t, a, &stateReporter{taken: t0, stopped: true})
	checkPage(t, h, "/services/web", token, []string{"web-app"}, []string{`aria-label="Restart web-`})
	if rec := send(h, http.MethodPost, "/services/web/containers/web-app/restart", token); rec.Code != http.StatusConflict {
		t.Errorf("POST = %d, want 409", rec.Code)
	}
	if len(a.asked) != 0 {
		t.Errorf("asked for %+v", a.asked)
	}
}

func TestCanRestartContainer(t *testing.T) {
	web := ServiceView{State: Degraded, Actions: []string{"restart"}}
	app := ContainerView{Name: "web-app", Expected: true}
	for _, tc := range []struct {
		name string
		v    ServiceView
		c    ContainerView
		want bool
	}{
		{"long-running", web, app, true},
		{"one-shot", web, ContainerView{Expected: true, Oneshot: true}, false},
		{"not in the spec", web, ContainerView{Found: true}, false},
		{"stopped", ServiceView{State: Stopped, Actions: web.Actions}, app, false},
		{"restart not allowed", ServiceView{State: Running, Actions: []string{"stop"}}, app, false},
		{"read-only host", ServiceView{State: Running, Actions: web.Actions, ReadOnly: true}, app, false},
	} {
		if got := tc.v.CanRestartContainer(tc.c); got != tc.want {
			t.Errorf("%s: %t, want %t", tc.name, got, tc.want)
		}
	}
}

// A stop asks for a confirmation, and a restart doesn't.
func TestStopConfirms(t *testing.T) {
	_, h := actionServer(t, &fakeActor{}, &stateReporter{taken: t0})
	body := send(h, http.MethodGet, "/services/web", testToken(t, map[string]any{"groups": "admins"})).Body.String()
	for form, want := range map[string]bool{restartForm: false, stopForm: true} {
		_, rest, ok := strings.Cut(body, form)
		tag, _, _ := strings.Cut(rest, ">")
		if !ok || strings.Contains(tag, `up-confirm="Stop web?`) != want {
			t.Errorf("form %s found: %t, with attributes %s; want a confirmation: %t", form, ok, tag, want)
		}
	}
}

// TestViewOnly checks that whoever isn't an admin gets disabled buttons and the
// reason, and that asking for an action anyway does nothing.
func TestViewOnly(t *testing.T) {
	admin := map[string]any{"groups": []string{"admins"}}
	for _, tc := range []struct {
		name  string
		token string
		setup func(*Server)
		want  string
	}{
		{"not an admin", testToken(t, map[string]any{"groups": []string{"family"}}), nil, "only admins, users with groups &#34;admins&#34;"},
		{"no groups", testToken(t, map[string]any{}), nil, "only admins"},
		{"no token", "", nil, "no ID token that can be read"},
		{"not a token", "nope", nil, "no ID token that can be read"},
		{"no sign-in", testToken(t, admin), func(s *Server) { s.UserHeader = "" }, "has no sign-in"},
		{"no token header", testToken(t, admin), func(s *Server) { s.TokenHeader = "" }, "Set hlet.adminClaims"},
		{"no admins", testToken(t, admin), func(s *Server) { s.Spec.AdminClaims = nil }, "Set hlet.adminClaims"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &fakeActor{}
			s, h := actionServer(t, a, &stateReporter{taken: t0})
			if tc.setup != nil {
				tc.setup(s)
			}
			checkPage(t, h, "/services/web", tc.token, []string{`disabled aria-label="Restart web-app" title="View-only: `}, []string{containerForm})
			for _, page := range []string{"/", "/hosts/pi01", "/services/web"} {
				checkPage(t, h, page, tc.token, []string{`<p class="view-only">View-only: `, tc.want, ">Restart</button>", ">Stop</button>"}, []string{restartForm, stopForm})
			}
			for _, action := range []string{"restart", "stop", "containers/web-app/restart"} {
				if rec := send(h, http.MethodPost, "/services/web/"+action, tc.token); rec.Code != http.StatusForbidden {
					t.Errorf("POST %s = %d, want 403", action, rec.Code)
				}
			}
			if len(a.asked) != 0 {
				t.Errorf("asked for %+v", a.asked)
			}
		})
	}
}

// TestActionRefused checks the requests an admin's browser may send that the
// dashboard doesn't pass on: another site's, and what the spec doesn't allow.
func TestActionRefused(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		headers            []string
		want               int
	}{
		{"another site", http.MethodPost, "/services/web/restart", []string{"Sec-Fetch-Site", "cross-site"}, http.StatusForbidden},
		{"another subdomain", http.MethodPost, "/services/web/restart", []string{"Sec-Fetch-Site", "same-site"}, http.StatusForbidden},
		{"another origin, old browser", http.MethodPost, "/services/web/restart", []string{"Origin", "https://evil.example"}, http.StatusForbidden},
		{"a link", http.MethodGet, "/services/web/restart", nil, http.StatusMethodNotAllowed},
		{"no actions", http.MethodPost, "/services/db/restart", nil, http.StatusForbidden},
		{"read-only host", http.MethodPost, "/services/cache/restart", nil, http.StatusForbidden},
		{"a container, from another site", http.MethodPost, "/services/web/containers/web-app/restart", []string{"Sec-Fetch-Site", "cross-site"}, http.StatusForbidden},
		{"a container, by a link", http.MethodGet, "/services/web/containers/web-app/restart", nil, http.StatusMethodNotAllowed},
		{"a container of a service without restart", http.MethodPost, "/services/db/containers/db-app/restart", nil, http.StatusForbidden},
		{"a container on a read-only host", http.MethodPost, "/services/cache/containers/cache-app/restart", nil, http.StatusForbidden},
		{"a one-shot container", http.MethodPost, "/services/web/containers/web-migrate/restart", nil, http.StatusForbidden},
		{"unknown container", http.MethodPost, "/services/web/containers/web-debug/restart", nil, http.StatusNotFound},
		{"a container of another service", http.MethodPost, "/services/web/containers/db-app/restart", nil, http.StatusNotFound},
		{"a container of an unknown service", http.MethodPost, "/services/nope/containers/web-app/restart", nil, http.StatusNotFound},
		{"stopping a container", http.MethodPost, "/services/web/containers/web-app/stop", nil, http.StatusNotFound},
		{"unknown verb", http.MethodPost, "/services/web/start", nil, http.StatusNotFound},
		{"unknown service", http.MethodPost, "/services/nope/restart", nil, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &fakeActor{}
			s, h := actionServer(t, a, &stateReporter{taken: t0})
			// The host refuses even an action the service lists.
			cache := s.Spec.Services["cache"]
			cache.Actions = []string{"restart"}
			s.Spec.Services["cache"] = cache
			if rec := send(h, tc.method, tc.path, testToken(t, map[string]any{"groups": "admins"}), tc.headers...); rec.Code != tc.want {
				t.Errorf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
			}
			if len(a.asked) != 0 {
				t.Errorf("asked for %+v", a.asked)
			}
		})
	}
	// Nor can another site frame the page to have a button clicked.
	_, h := actionServer(t, &fakeActor{}, &stateReporter{taken: t0})
	if got := send(h, http.MethodGet, "/", "").Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Errorf("Content-Security-Policy = %q", got)
	}
}

// An action returns to the page it was asked from, and nowhere else.
func TestActionReturns(t *testing.T) {
	for referer, want := range map[string]string{
		"https://dash.example.com/":            "/",
		"https://dash.example.com/hosts/pi01":  "/hosts/pi01",
		"https://dash.example.com/services/db": "/services/web",
		"https://dash.example.com//evil.com":   "/services/web",
		"":                                     "/services/web",
	} {
		r := httptest.NewRequest(http.MethodPost, "/services/web/restart", nil)
		r.Header.Set("Referer", referer)
		if got := returnPath(r, "web"); got != want {
			t.Errorf("from %q, returns to %q, want %q", referer, got, want)
		}
	}
}

// roundTrip answers requests without a network.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestHletsAct checks what the dashboard sends hlet, and what it makes of each
// answer: an hlet too old for actions has no such route.
func TestHletsAct(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"done", http.StatusNoContent, "", ""},
		{"refused", http.StatusForbidden, "the user isn't an admin\n", "the user isn't an admin"},
		{"busy", http.StatusConflict, "another hl command is running\n", "another hl command is running"},
		{"failed", http.StatusInternalServerError, "", "hlet on pi01 answered 500 Internal Server Error"},
		{"older hlet", http.StatusNotFound, "404 page not found\n", "hlet on pi01 is too old to act on services: run hl host apply pi01"},
		{"older hlet, other method", http.StatusMethodNotAllowed, "", "run hl host apply pi01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *http.Request
			h := actingHlets(func(r *http.Request) (*http.Response, error) {
				got = r
				w := httptest.NewRecorder()
				w.Header().Set("Date", t0.Format(http.TimeFormat))
				w.WriteHeader(tc.status)
				w.WriteString(tc.body)
				return w.Result(), nil
			})
			at, err := h.Act(t.Context(), "pi01", "web", "", "restart", "the-token")
			if got.Method != http.MethodPost || got.URL.String() != "https://192.0.2.1:9450/services/web/restart" || got.Header.Get("Authorization") != "Bearer the-token" {
				t.Errorf("sent %s %s with Authorization %q", got.Method, got.URL, got.Header.Get("Authorization"))
			}
			if tc.want == "" {
				if err != nil || !at.Equal(t0) {
					t.Errorf("Act = %v, %v; want %v", at, err, t0)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
	var path string
	h := actingHlets(func(r *http.Request) (*http.Response, error) {
		path = r.URL.Path
		w := httptest.NewRecorder()
		w.WriteHeader(http.StatusNotFound)
		return w.Result(), nil
	})
	_, err := h.Act(t.Context(), "pi01", "web", "web-app", "restart", "the-token")
	if want := "/services/web/containers/web-app/restart"; path != want {
		t.Errorf("a container: sent to %s, want %s", path, want)
	}
	if err == nil || !strings.Contains(err.Error(), "too old to restart single containers: run hl host apply pi01") {
		t.Errorf("a container, older hlet: error = %v", err)
	}
	h = actingHlets(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") })
	if _, err := h.Act(t.Context(), "pi01", "web", "", "restart", "the-token"); err == nil || !strings.Contains(err.Error(), "hlet on pi01 can't be reached") {
		t.Errorf("unreachable: error = %v", err)
	}
	// The host may be acting on a request that was sent.
	h = actingHlets(func(r *http.Request) (*http.Response, error) {
		httptrace.ContextClientTrace(r.Context()).WroteHeaders()
		return nil, errors.New("connection reset")
	})
	if _, err := h.Act(t.Context(), "pi01", "web", "", "restart", "the-token"); err == nil || !strings.Contains(err.Error(), "it may still be running") {
		t.Errorf("connection lost: error = %v", err)
	}
	if _, err := h.Act(t.Context(), "pi03", "web", "", "restart", "the-token"); err == nil {
		t.Error("acted on a host that isn't in the spec")
	}
}

// actingHlets returns a client of pi01's hlet, whose requests go to rt. Its
// Timeout, for reports, is too short for an action.
func actingHlets(rt roundTrip) *Hlets {
	return &Hlets{
		Spec:        &Spec{Port: 9450, Hosts: map[string]SpecHost{"pi01": {Address: "192.0.2.1"}}},
		TrustDomain: svidtest.Domain,
		clients:     map[string]*http.Client{"pi01": {Transport: rt, Timeout: time.Nanosecond}},
	}
}
