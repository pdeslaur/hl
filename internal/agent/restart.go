package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

// Restart restarts the main units each scope last applied, as the manifest
// records them: every scope concurrently, each one's units in order. It
// fails before restarting anything if a scope has no main unit.
func (a *Agent) Restart(ctx context.Context, scopes []string) error {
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
		m = &bundle.Manifest{}
	}

	mains := make([][]bundle.Unit, len(scopes))
	for i, scope := range scopes {
		for _, u := range m.Units {
			if u.Scope == scope && u.Main {
				mains[i] = append(mains[i], u.Unit)
			}
		}
		if len(mains[i]) == 0 {
			return fmt.Errorf("%s has no main unit to restart: hl apply it first", scope)
		}
	}

	errs := make([]error, len(scopes))
	var wg sync.WaitGroup
	for i := range scopes {
		wg.Go(func() {
			for _, u := range mains[i] {
				d, err := a.driver(u.Manager.Init)
				if err == nil {
					err = d.Run(ctx, u, "restart")
				}
				if err != nil {
					errs[i] = errors.Join(errs[i], fmt.Errorf("%s restart: %w", u.Name, err))
				}
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
