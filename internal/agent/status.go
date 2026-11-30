package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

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

		// Each manager is asked once, for its units in manifest order.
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

func (a *Agent) managerStatus(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	d, err := a.driver(m.Init)
	if err != nil {
		return nil, err
	}
	us, err := d.Status(ctx, m, units)
	if err != nil {
		who := string(m.Init)
		if m.User != "" {
			who += " manager of " + m.User
		}
		return nil, fmt.Errorf("%s: %w", who, err)
	}
	return us, nil
}
