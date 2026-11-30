package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// settlingDriver fails to run units, then reports each poll's next state.
type settlingDriver struct {
	mu     sync.Mutex
	states []string
	polls  int
}

func (d *settlingDriver) Run(context.Context, bundle.Unit, string) error {
	return errors.New("exit status 1")
}

func (d *settlingDriver) Reload(context.Context, bundle.Manager) error { return nil }

func (d *settlingDriver) Status(_ context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := d.states[min(d.polls, len(d.states)-1)]
	d.polls++
	// A user manager reports its other failed units too.
	return []wire.UnitStatus{
		{Name: "other.service", Manager: m, Active: "failed", Undeclared: true},
		{Name: units[0], Manager: m, Active: state},
	}, nil
}

func TestRunSettled(t *testing.T) {
	u := bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd, User: "svc"}, Name: "svc-relay.service"}
	for _, tc := range []struct {
		name   string
		verb   string
		settle time.Duration
		states []string
		ok     bool
		// polls is how often it asks for the unit's state, -1 for any.
		polls int
	}{
		{name: "comes up", verb: "restart", settle: time.Second, states: []string{"activating", "activating", "active"}, ok: true, polls: 3},
		{name: "given up on", verb: "start", settle: time.Second, states: []string{"activating", "failed"}, polls: 2},
		{name: "never comes up", verb: "restart", settle: 60 * time.Millisecond, states: []string{"activating"}, polls: -1},
		{name: "not waited for", verb: "restart", states: []string{"active"}},
		{name: "a stop", verb: "stop", settle: time.Second, states: []string{"active"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &settlingDriver{states: tc.states}
			a := &Agent{Settle: tc.settle}
			err := a.runSettled(context.Background(), d, u, tc.verb)
			if (err == nil) != tc.ok {
				t.Errorf("err = %v, want ok %v", err, tc.ok)
			}
			if tc.polls >= 0 && d.polls != tc.polls {
				t.Errorf("polled %d times, want %d", d.polls, tc.polls)
			}
		})
	}
}
