package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Restart restarts the main units each scope last applied, as the manifest
// records them: every scope concurrently, each one's units in order. It
// fails before restarting anything if a scope has no main unit.
func (a *Agent) Restart(ctx context.Context, scopes []string) error {
	return a.runMains(ctx, scopes, "restart")
}

// RestartContainer restarts one container of the scope's service, by podman's
// name of it, such as media-vpn: its unit, as the manifest records it. The pod
// and its other containers keep running, but those that require the container or
// are bound to it, which systemd restarts too.
func (a *Agent) RestartContainer(ctx context.Context, scope, container string) error {
	m, unlock, err := a.lockManifest()
	if err != nil {
		return err
	}
	defer unlock()

	name := container + ".service"
	i := slices.IndexFunc(m.Units, func(u wire.ManifestUnit) bool {
		// A service's containers are the units its pod starts.
		return u.Scope == scope && u.Name == name && u.PartOf != ""
	})
	if i < 0 {
		return fmt.Errorf("%s has no container %s to restart: hl apply it first", scope, container)
	}
	return a.runUnit(ctx, m.Units[i].Unit, "restart")
}

// Stop stops the main units each scope last applied, as Restart restarts
// them, each one's units in reverse order. They stay stopped until a restart,
// an apply that restarts them, or a reboot.
func (a *Agent) Stop(ctx context.Context, scopes []string) error {
	return a.runMains(ctx, scopes, "stop")
}

func (a *Agent) runMains(ctx context.Context, scopes []string, verb string) error {
	m, unlock, err := a.lockManifest()
	if err != nil {
		return err
	}
	defer unlock()

	mains := make([][]bundle.Unit, len(scopes))
	for i, scope := range scopes {
		for _, u := range m.Units {
			if u.Scope == scope && u.Main {
				mains[i] = append(mains[i], u.Unit)
			}
		}
		if len(mains[i]) == 0 {
			return fmt.Errorf("%s has no main unit to %s: hl apply it first", scope, verb)
		}
		if verb == "stop" {
			slices.Reverse(mains[i])
		}
	}

	errs := make([]error, len(scopes))
	var wg sync.WaitGroup
	for i := range scopes {
		wg.Go(func() {
			for _, u := range mains[i] {
				errs[i] = errors.Join(errs[i], a.runUnit(ctx, u, verb))
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// lockManifest takes the lock and returns the last applied manifest, an empty
// one before the first apply, and what releases the lock.
func (a *Agent) lockManifest() (*wire.Manifest, func(), error) {
	unlock, err := a.lock()
	if err != nil {
		return nil, nil, err
	}
	m, err := a.Manifest()
	if err != nil {
		unlock()
		return nil, nil, err
	}
	if m == nil {
		m = &wire.Manifest{}
	}
	return m, unlock, nil
}

// runUnit runs verb on the unit through its manager's driver, as runSettled
// does, and names both in its error.
func (a *Agent) runUnit(ctx context.Context, u bundle.Unit, verb string) error {
	d, err := a.driver(u.Manager.Init)
	if err == nil {
		err = a.runSettled(ctx, d, u, verb)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", u.Name, verb, err)
	}
	return nil
}

// waitLimit bounds Wait. A restart that worked would count as failed if it
// weren't below TimeoutStartSec in hl-restart@.service, which systemd counts
// anew for each of the unit's commands, and, added to the restart's own time,
// below startTimeout in internal/hlet, which covers both.
const waitLimit = 3 * time.Minute

// Wait polls the units of the scope's containers every second until none is
// starting, one failed or is being retried, or waitLimit passes. None of these
// is an error. It doesn't take the lock, so a slow container doesn't hold up
// other agents.
func (a *Agent) Wait(ctx context.Context, scope string) error {
	m, err := a.Manifest()
	if err != nil {
		return err
	}
	if m == nil {
		return nil
	}
	containers := map[bundle.Manager][]string{}
	for _, u := range m.Units {
		// A service's containers are the units its pod starts.
		if u.Scope == scope && u.PartOf != "" {
			containers[u.Manager] = append(containers[u.Manager], u.Name)
		}
	}

	waitCtx, cancel := context.WithTimeout(ctx, waitLimit)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		starting, err := a.starting(waitCtx, containers)
		if waitCtx.Err() == nil && (err != nil || !starting) {
			return err
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() == nil {
				clog.FromContext(ctx).Warn("containers are still starting", "scope", scope, "waited", waitLimit)
			}
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// starting reports whether any of the containers' units, by manager, is
// starting, and none failed or is being retried.
func (a *Agent) starting(ctx context.Context, containers map[bundle.Manager][]string) (bool, error) {
	starting := false
	for mgr, names := range containers {
		units, err := a.managerSnapshot(ctx, mgr, names)
		if err != nil {
			return false, err
		}
		for _, u := range units {
			switch {
			case u.Undeclared:
				// Left over from a container the spec no longer has.
			case u.Starting(), u.Active == "failed" && u.Job != 0:
				// One that failed before the restart stays failed until its
				// job runs.
				starting = true
			case u.Active == "activating", u.Active == "failed":
				return false, nil
			}
		}
	}
	return starting, nil
}

// RunStopped stops the main units the scope last applied, runs the unit to
// completion, and starts the main units again unless KeepStopped. When the
// unit fails, the main units stay stopped: the scope's data may be half
// restored. Starting a main unit again does the restart an apply owes it.
func (a *Agent) RunStopped(ctx context.Context, r wire.StoppedRun) error {
	m, unlock, err := a.lockManifest()
	if err != nil {
		return err
	}
	defer unlock()

	var mains []bundle.Unit
	for _, u := range m.Units {
		if u.Scope == r.Scope && u.Main {
			mains = append(mains, u.Unit)
		}
	}
	if len(mains) == 0 {
		return fmt.Errorf("%s has no main unit to stop: hl apply it first", r.Scope)
	}

	run := func(u bundle.Unit, verb string) error {
		d, err := a.driver(u.Manager.Init)
		if err == nil {
			err = d.Run(ctx, u, verb)
		}
		if err != nil {
			return fmt.Errorf("%s %s: %w", u.Name, verb, err)
		}
		return nil
	}
	// An apply that ended before restarting a unit may not have reloaded its
	// manager either.
	reloaded := map[bundle.Manager]bool{}
	for _, u := range m.Units {
		if _, owed := m.Restarts[unitKey(u.Unit)]; !owed || u.Scope != r.Scope || (!u.Main && u.PartOf == "") || reloaded[u.Manager] {
			continue
		}
		d, err := a.driver(u.Manager.Init)
		if err == nil {
			err = d.Reload(ctx, u.Manager)
		}
		if err != nil {
			return fmt.Errorf("reloading %s: %w", managerName(u.Manager), err)
		}
		reloaded[u.Manager] = true
	}
	for _, u := range slices.Backward(mains) {
		if err := run(u, "stop"); err != nil {
			return err
		}
	}
	if err := run(r.Unit, "start"); err != nil {
		return fmt.Errorf("%w; %s stays stopped", err, r.Scope)
	}
	if r.KeepStopped {
		return nil
	}
	for _, u := range mains {
		if err := run(u, "start"); err != nil {
			return err
		}
		if err := a.clearRestart(m, u); err != nil {
			return err
		}
	}
	return nil
}

// Status reports the state of the units each scope last applied, as the
// manifest records them, in the order of scopes. A scope never applied has
// none. A manager failing to report is recorded in its scope's status.
func (a *Agent) Status(ctx context.Context, scopes []string) ([]*wire.Status, error) {
	m, err := a.Manifest()
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = &wire.Manifest{}
	}

	statuses := make([]*wire.Status, len(scopes))
	var wg sync.WaitGroup
	for i, scope := range scopes {
		st := &wire.Status{Scope: scope, Applied: m.Scopes[scope]}
		statuses[i] = st

		managers, units := scopeManagers(m, scope)
		wg.Go(func() {
			for _, mgr := range managers {
				us, err := a.managerStatus(ctx, mgr, units[mgr])
				if err != nil {
					st.Errors = append(st.Errors, err.Error())
					continue
				}
				st.Units = append(st.Units, us...)
			}
		})
	}
	wg.Wait()
	return statuses, nil
}

// scopeManagers returns the managers of the scope's units, each once, in the
// order the manifest first names them, and each one's unit names in manifest
// order.
func scopeManagers(m *wire.Manifest, scope string) ([]bundle.Manager, map[bundle.Manager][]string) {
	var managers []bundle.Manager
	units := map[bundle.Manager][]string{}
	for _, u := range m.Units {
		if u.Scope != scope {
			continue
		}
		if _, ok := units[u.Manager]; !ok {
			managers = append(managers, u.Manager)
		}
		units[u.Manager] = append(units[u.Manager], u.Name)
	}
	return managers, units
}

// managerName names a manager in errors, such as "systemd manager of svc"
// for a user's, or "systemd" for the system's.
func managerName(m bundle.Manager) string {
	name := string(m.Init)
	if m.User != "" {
		name += " manager of " + m.User
	}
	return name
}

func (a *Agent) managerStatus(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	d, err := a.driver(m.Init)
	if err != nil {
		return nil, err
	}
	us, err := d.Status(ctx, m, units)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", managerName(m), err)
	}
	return us, nil
}

// runSettled runs verb, and when starting or restarting the unit fails, waits up
// to a.Settle for its manager's restarts to bring it up. Hosts apply
// concurrently, so what a unit needs may be restarting on another host: a
// container exits then, and systemd starts it again every RestartSec until
// it's back.
func (a *Agent) runSettled(ctx context.Context, d Driver, u bundle.Unit, verb string) error {
	err := d.Run(ctx, u, verb)
	if err == nil || (verb != "start" && verb != "restart") || a.Settle <= 0 {
		return err
	}
	if !a.settled(ctx, d, u) {
		return err
	}
	clog.FromContext(ctx).Warn("came up after failing to start", "unit", u.Name, "verb", verb, "user", u.Manager.User, "error", err)
	return nil
}

// settled polls the unit's state for up to a.Settle, every thirtieth of it,
// reporting whether it became active. It stops early once the unit is
// neither active nor activating: its manager gave up, or won't restart it.
func (a *Agent) settled(ctx context.Context, d Driver, u bundle.Unit) bool {
	ctx, cancel := context.WithTimeout(ctx, a.Settle)
	defer cancel()
	tick := time.NewTicker(a.Settle / 30)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
		statuses, err := d.Status(ctx, u.Manager, []string{u.Name})
		if err != nil {
			return false
		}
		for _, s := range statuses {
			if s.Name != u.Name {
				continue
			}
			switch s.Active {
			case "active":
				return true
			case "activating":
			default:
				return false
			}
		}
	}
}
