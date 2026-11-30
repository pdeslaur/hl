package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Restart restarts the main units each scope last applied, as the manifest
// records them: every scope concurrently, each one's units in order. It
// fails before restarting anything if a scope has no main unit.
func (a *Agent) Restart(ctx context.Context, scopes []string) error {
	return a.runMains(ctx, scopes, "restart")
}

// Stop stops the main units each scope last applied, as Restart restarts
// them, each one's units in reverse order. They stay stopped until a restart,
// an apply that restarts them, or a reboot.
func (a *Agent) Stop(ctx context.Context, scopes []string) error {
	return a.runMains(ctx, scopes, "stop")
}

func (a *Agent) runMains(ctx context.Context, scopes []string, verb string) error {
	unlock, err := a.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m, err := a.Manifest()
	if err != nil {
		return err
	}
	if m == nil {
		m = &wire.Manifest{}
	}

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
				d, err := a.driver(u.Manager.Init)
				if err == nil {
					err = a.runSettled(ctx, d, u, verb)
				}
				if err != nil {
					errs[i] = errors.Join(errs[i], fmt.Errorf("%s %s: %w", u.Name, verb, err))
				}
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
