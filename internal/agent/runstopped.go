package agent

import (
	"context"
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// RunStopped stops the main units the scope last applied, runs the unit to
// completion, and starts the main units again unless KeepStopped. When the
// unit fails, the main units stay stopped: the scope's data may be half
// restored.
func (a *Agent) RunStopped(ctx context.Context, r wire.StoppedRun) error {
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
	}
	return nil
}
