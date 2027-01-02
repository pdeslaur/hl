package hlet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/pdeslaur/hl/bundle"
)

const (
	// checkTimeout bounds checking a token, the requests to its issuer
	// included.
	checkTimeout = 10 * time.Second
	// startTimeout bounds waiting for an action's unit, whose own
	// TimeoutStartSec is 20 minutes.
	startTimeout = 25 * time.Minute
)

// ErrBusy is Start's error when another hl-agent was at work on the host, so
// the unit did nothing.
var ErrBusy = errors.New("another hl command is running on the host: try again once it ends")

// errNotAllowed refuses an action without a unit on the host.
var errNotAllowed = errors.New("the spec doesn't allow it on this host")

// unitWord matches the names of services, which are users' names, and those
// podman gives containers. systemctl takes them as they are, not as a path or a
// pattern, and neither holds the colon between the two in a unit's name.
var unitWord = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// Actions restarts and stops the host's services, and restarts their
// containers, for the dashboard, when an admin asks.
type Actions struct {
	// Units is the directory holding a unit for each action the spec allows,
	// hl-<action>@<service>.service or hl-restart@<service>:<container>.service,
	// which comes and goes with the service's bundle.
	Units string
	// Issuer signs the dashboard's users in, as its client ClientID. Without
	// either, every action is refused.
	Issuer, ClientID string
	// Claims are what an admin's token holds: each claim is the value here, or
	// a list with it. Without any, every action is refused.
	Claims map[string]string
	// Client makes the requests to Issuer; http.DefaultClient if nil.
	Client *http.Client
	// Start starts a unit and waits for it to end. Its error is ErrBusy, or
	// says why the unit failed.
	Start func(ctx context.Context, unit string) error
}

// admin is who a token says is signed in.
type admin struct {
	Subject string `json:"sub"`
	Name    string `json:"preferred_username"`
}

// service serves an action on a service.
func (a *Actions) service(w http.ResponseWriter, r *http.Request) {
	service, action := r.PathValue("service"), r.PathValue("action")
	ctx := clog.WithValues(r.Context(), "service", service, "action", action)
	unit, err := a.allowed(service, action)
	a.serve(ctx, w, r, unit, err)
}

// container serves the restart of one container, by podman's name of it.
func (a *Actions) container(w http.ResponseWriter, r *http.Request) {
	service, container := r.PathValue("service"), r.PathValue("container")
	ctx := clog.WithValues(r.Context(), "service", service, "container", container, "action", "restart")
	unit, err := a.allowedContainer(service, container)
	a.serve(ctx, w, r, unit, err)
}

// serve starts unit, an action's, once every check passes: the spec has to
// allow it, or notAllowed says why not. It answers 204 when the action worked,
// 403 when it's refused, 409 when the host is busy, and 500 when it failed,
// each error with a reason as text. The log says who asked for what, and the
// outcome, but never holds the token.
func (a *Actions) serve(ctx context.Context, w http.ResponseWriter, r *http.Request, unit string, notAllowed error) {
	if notAllowed != nil {
		refuse(ctx, w, notAllowed)
		return
	}
	who, err := a.authorize(ctx, r.Header.Get("Authorization"))
	ctx = clog.WithValues(ctx, "user", who.Name, "subject", who.Subject)
	if err != nil {
		refuse(ctx, w, err)
		return
	}

	// Not the request's context: a dashboard that goes away, as when it
	// restarts itself, mustn't leave the outcome unknown.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	defer cancel()
	log := clog.FromContext(ctx)
	log.Info("action started")
	switch err := a.Start(ctx, unit); {
	case err == nil:
		log.Info("action done")
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrBusy):
		log.Warn("action not run: the host is busy")
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		log.Error("action failed", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func refuse(ctx context.Context, w http.ResponseWriter, err error) {
	clog.FromContext(ctx).Warn("action refused", "reason", err)
	http.Error(w, err.Error(), http.StatusForbidden)
}

// allowed returns the unit running action on service, if the spec allows it.
func (a *Actions) allowed(service, action string) (string, error) {
	if (action != "restart" && action != "stop") || !unitWord.MatchString(service) {
		return "", errors.New("no such action")
	}
	return a.installed(fmt.Sprintf("hl-%s@%s.service", action, service))
}

// allowedContainer returns the unit restarting container, if the spec has the
// service run it and allows restart. A one-shot has no such unit.
func (a *Actions) allowedContainer(service, container string) (string, error) {
	if !unitWord.MatchString(service) || !unitWord.MatchString(container) {
		return "", errors.New("no such container")
	}
	unit, err := a.installed(fmt.Sprintf("hl-restart@%s:%s.service", service, container))
	if errors.Is(err, errNotAllowed) {
		// An older hl applied the service without its containers' units.
		return "", fmt.Errorf("%w: if it should, run hl apply %s", err, service)
	}
	return unit, err
}

// installed returns unit, an action's, if its file is on the host, as it is
// while the spec allows the action.
func (a *Actions) installed(unit string) (string, error) {
	fi, err := os.Lstat(filepath.Join(a.Units, unit))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.Mode().IsRegular()) {
		return "", errNotAllowed
	}
	if err != nil {
		return "", fmt.Errorf("checking that the spec allows it: %w", err)
	}
	return unit, nil
}

// authorize checks that header, a request's Authorization, bears the ID token
// of an admin signed in to the dashboard, and returns who that is, even when
// it's no admin. It asks the issuer for its keys each time, so nothing is
// accepted while the issuer can't be reached, nor under a key it withdrew.
func (a *Actions) authorize(ctx context.Context, header string) (admin, error) {
	var who admin
	if a.Issuer == "" || a.ClientID == "" || len(a.Claims) == 0 {
		return who, errors.New("the lab needs hlet.adminClaims and the dashboard's https.auth")
	}
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return who, errors.New("no token of the user's")
	}

	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if a.Client != nil {
		ctx = oidc.ClientContext(ctx, a.Client)
	}
	provider, err := oidc.NewProvider(ctx, a.Issuer)
	if err != nil {
		return who, fmt.Errorf("the issuer can't be asked about the user's token: %w", err)
	}
	t, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: a.ClientID}).Verify(ctx, token)
	if err != nil {
		return who, fmt.Errorf("the user's token isn't valid: %w", err)
	}
	// Only an ID token for the client alone is accepted: another audience, such
	// as the issuer or an API, may mean an access token.
	if len(t.Audience) != 1 {
		return who, errors.New("the user's token isn't an ID token for the dashboard alone")
	}
	if err := t.Claims(&who); err != nil {
		return who, errors.New("the user's token has claims of the wrong type")
	}
	var claims map[string]any
	if err := t.Claims(&claims); err != nil {
		return who, fmt.Errorf("the user's token has claims that can't be read: %w", err)
	}
	if name, missing := MissingClaim(claims, a.Claims); missing {
		return who, fmt.Errorf("the user isn't an admin: their token's %s claim isn't %q, nor a list with it", name, a.Claims[name])
	}
	return who, nil
}

// MissingClaim returns the first of the admins' claims, by name, that a
// token's claims don't hold, and whether there is one.
func MissingClaim(claims map[string]any, admins map[string]string) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(admins)) {
		if !holds(claims[name], admins[name]) {
			return name, true
		}
	}
	return "", false
}

// holds reports whether claim, as JSON decodes it, is want or a list with it.
func holds(claim any, want string) bool {
	if list, ok := claim.([]any); ok {
		return slices.Contains(list, any(want))
	}
	return claim == want
}

// StartUnit has systemd start unit, a oneshot, and waits for it to end.
// systemctl asks over D-Bus, where polkit lets hlet start the units of the
// actions its spec allows.
func StartUnit(ctx context.Context, unit string) error {
	out, err := exec.CommandContext(ctx, "systemctl", "start", "--no-ask-password", unit).CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("gave up waiting for %s: %w", unit, ctx.Err())
	}
	// systemctl exits with 1 when the unit failed, and with another status when
	// it wasn't started, as when polkit refuses: what the unit shows then is
	// from an earlier run.
	if e, ok := errors.AsType[*exec.ExitError](err); ok && e.ExitCode() == 1 {
		show, err := exec.CommandContext(ctx, "systemctl", "show", "--property=Result,ExecMainStatus", unit).Output()
		if err != nil {
			return fmt.Errorf("%s failed, and its result can't be read: %w", unit, err)
		}
		lines := strings.Split(strings.TrimSpace(string(show)), "\n")
		if slices.Contains(lines, "Result=exit-code") && slices.Contains(lines, "ExecMainStatus="+strconv.Itoa(bundle.ExitLocked)) {
			return ErrBusy
		}
	}
	return fmt.Errorf("starting %s: %w: %s", unit, err, strings.TrimSpace(string(out)))
}
