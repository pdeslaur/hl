package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/internal/hlet"
)

const (
	// actionTimeout bounds an action, a little over the 25 minutes hlet gives
	// its unit.
	actionTimeout = 26 * time.Minute
	// snapshotTimeout bounds waiting, once an action worked, for a snapshot
	// showing the new state. The host starts one right away, which its agent
	// gives up on after 25 seconds.
	snapshotTimeout = 40 * time.Second
	// failureKept is how long a failed action is shown, unless another one on
	// the service replaces it.
	failureKept = time.Hour
)

// Actor has a host's hlet act on a service, with the ID token of the user
// asking. Once the action worked, it returns when, by the host's clock. Its
// error says why the action wasn't done, for the user to read.
type Actor interface {
	Act(ctx context.Context, host, service, action, token string) (time.Time, error)
}

// Act implements Actor. It isn't bound by Timeout, as an action may take
// minutes, but by ctx.
func (h *Hlets) Act(ctx context.Context, host, service, action, token string) (time.Time, error) {
	c, base, err := h.client(host)
	if err != nil {
		return time.Time{}, err
	}
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/services/"+url.PathEscape(service)+"/"+url.PathEscape(action), nil)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Transport: c.Transport}).Do(req)
	if err != nil {
		if sent.Load() {
			return time.Time{}, fmt.Errorf("lost the connection to hlet on %s, so it may still be running: %w", host, err)
		}
		return time.Time{}, fmt.Errorf("hlet on %s can't be reached: %w", host, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		// Without a date, any snapshot will do.
		at, _ := http.ParseTime(resp.Header.Get("Date"))
		return at, nil
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return time.Time{}, fmt.Errorf("hlet on %s is too old to act on services: run hl host apply %s", host, host)
	}
	reason, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if text := strings.TrimSpace(string(reason)); err == nil && text != "" {
		return time.Time{}, errors.New(text)
	}
	return time.Time{}, fmt.Errorf("hlet on %s answered %s", host, resp.Status)
}

// ActionStatus is a service's action: running, or failed with Err. One that
// worked is forgotten, as the service's state shows it.
type ActionStatus struct {
	// Label is the button's: Restart, Start or Stop.
	Label string
	// Err is why it wasn't done; "" while it runs.
	Err string
	// Ended is when it failed.
	Ended time.Time
}

// Running reports whether the action is still running.
func (a ActionStatus) Running() bool { return a.Err == "" }

// Progress is the button's label while the action runs.
func (a ActionStatus) Progress() string {
	switch a.Label {
	case "Stop":
		return "Stopping…"
	case "Start":
		return "Starting…"
	default:
		return "Restarting…"
	}
}

// actionLog holds each service's last action, in memory: a dashboard that
// restarts forgets them, its own restart included.
type actionLog struct {
	mu       sync.Mutex
	statuses map[string]ActionStatus
}

// start records that label runs on service, unless an action already does.
func (l *actionLog) start(service, label string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, ok := l.statuses[service]; ok && st.Running() {
		return false
	}
	if l.statuses == nil {
		l.statuses = map[string]ActionStatus{}
	}
	l.statuses[service] = ActionStatus{Label: label}
	return true
}

func (l *actionLog) fail(service, reason string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.statuses[service]
	st.Err, st.Ended = reason, at
	l.statuses[service] = st
}

func (l *actionLog) done(service string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.statuses, service)
}

// get returns service's action to show at now, or nil.
func (l *actionLog) get(service string, now time.Time) *ActionStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.statuses[service]
	if !ok || (!st.Running() && now.Sub(st.Ended) > failureKept) {
		return nil
	}
	return &st
}

// act starts an action the spec allows, for an admin, and returns to the page
// it was asked from, which follows it. hlet checks both again, and decides.
func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	name, action := r.PathValue("name"), r.PathValue("action")
	ss, ok := s.Spec.Services[name]
	if !ok || (action != "restart" && action != "stop") {
		http.NotFound(w, r)
		return
	}
	v := service(s.Spec, name, s.Reporter.Report(r.Context(), ss.Host), s.Now())
	label, allowed := v.RestartLabel(), v.CanRestart()
	if action == "stop" {
		label, allowed = "Stop", v.CanStop()
	}
	if !allowed {
		http.Error(w, "the spec doesn't allow it", http.StatusForbidden)
		return
	}
	token, denied := s.admin(r)
	if denied != "" {
		http.Error(w, "View-only: "+denied, http.StatusForbidden)
		return
	}
	if s.actions.start(name, label) {
		// Not the request's context: the action outlives it.
		ctx := clog.WithValues(context.WithoutCancel(r.Context()), "service", name, "action", action)
		go s.runAction(ctx, ss.Host, name, action, token)
	}
	http.Redirect(w, r, returnPath(r, name), http.StatusSeeOther)
}

// runAction runs an action to its end, and until its host reports the new
// state when it worked.
func (s *Server) runAction(ctx context.Context, host, name, action, token string) {
	actx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	ended, err := s.Actor.Act(actx, host, name, action, token)
	if err != nil {
		clog.FromContext(ctx).Warn("action not done", "error", err)
		s.actions.fail(name, err.Error(), s.Now())
		return
	}
	// HTTP dates have no fraction, and the snapshot may start just before the
	// answer.
	s.awaitSnapshot(ctx, host, ended.Add(-time.Second))
	s.actions.done(name)
}

// awaitSnapshot waits until host's report has a snapshot taken since a time,
// or snapshotTimeout.
func (s *Server) awaitSnapshot(ctx context.Context, host string, since time.Time) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if rep := s.Reporter.Report(ctx, host); rep.Snapshot != nil && !rep.Snapshot.Taken.Before(since) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// returnPath is the page an action was asked from, or the service's.
func returnPath(r *http.Request, service string) string {
	if u, err := url.Parse(r.Referer()); err == nil && (u.Path == "/" || strings.HasPrefix(u.Path, "/hosts/")) {
		return (&url.URL{Path: u.Path}).String()
	}
	return (&url.URL{Path: "/services/" + service}).String()
}

// admin returns the ID token of the admin asking, or why the user can't act.
// It doesn't verify the token, which hlet does: this only spares the user a
// refusal.
func (s *Server) admin(r *http.Request) (token, denied string) {
	switch {
	case s.UserHeader == "":
		return "", "the dashboard has no sign-in, so it can't tell who is an admin. Set its service's https.auth."
	case s.TokenHeader == "" || len(s.Spec.AdminClaims) == 0:
		return "", "the lab doesn't say who its admins are. Set hlet.adminClaims."
	}
	token = r.Header.Get(s.TokenHeader)
	claims, err := tokenClaims(token)
	if err != nil {
		clog.FromContext(r.Context()).Debug("reading the user's ID token", "error", err)
		return "", "your sign-in has no ID token that can be read. Sign out, then in again."
	}
	if _, missing := hlet.MissingClaim(claims, s.Spec.AdminClaims); missing {
		var want []string
		for _, name := range slices.Sorted(maps.Keys(s.Spec.AdminClaims)) {
			want = append(want, fmt.Sprintf("%s %q", name, s.Spec.AdminClaims[name]))
		}
		return "", "only admins, users with " + strings.Join(want, " and ") + ", can act on services. If you just became one, sign out, then in again."
	}
	return token, ""
}

// tokenClaims returns the claims of a JWT, without verifying it.
func tokenClaims(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("a JWT whose claims aren't base64")
	}
	var claims map[string]any
	if err := json.Unmarshal(b, &claims); err != nil {
		return nil, errors.New("a JWT whose claims aren't a JSON object")
	}
	return claims, nil
}
