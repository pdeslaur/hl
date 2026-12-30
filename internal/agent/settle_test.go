package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// errRun is what settlingDriver fails to run units with.
var errRun = errors.New("exit status 1")

// settlingDriver fails to run units, then reports each poll's next state, or
// statusErr if it's set.
type settlingDriver struct {
	mu        sync.Mutex
	states    []string
	statusErr error
	polls     int
}

func (d *settlingDriver) Run(context.Context, bundle.Unit, string) error {
	return errRun
}

func (d *settlingDriver) Reload(context.Context, bundle.Manager) error { return nil }

func (d *settlingDriver) Status(_ context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.polls++
	if d.statusErr != nil {
		return nil, d.statusErr
	}
	state := d.states[min(d.polls, len(d.states))-1]
	// A user manager reports its other failed units too.
	return []wire.UnitStatus{
		{Name: "other.service", Manager: m, Active: "failed", Undeclared: true},
		{Name: units[0], Manager: m, Active: state},
	}, nil
}

func TestRunSettled(t *testing.T) {
	u := bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd, User: "svc"}, Name: "svc-relay.service"}
	for _, tc := range []struct {
		name      string
		verb      string
		settle    time.Duration
		states    []string
		statusErr error
		ok        bool
		// polls is how often it asks for the unit's state.
		polls int
	}{
		{name: "comes up", verb: "restart", settle: time.Minute, states: []string{"activating", "activating", "active"}, ok: true, polls: 3},
		{name: "given up on", verb: "start", settle: time.Minute, states: []string{"activating", "failed"}, polls: 2},
		// The extra nanosecond puts the deadline just after the 30th tick. At the
		// same instant, select could pick either.
		{name: "never comes up", verb: "restart", settle: time.Minute + time.Nanosecond, states: []string{"activating"}, polls: 30},
		{name: "state unknown", verb: "restart", settle: time.Minute, statusErr: errors.New("connection refused"), polls: 1},
		{name: "not waited for", verb: "restart", states: []string{"active"}},
		{name: "a stop", verb: "stop", settle: time.Minute, states: []string{"active"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &settlingDriver{states: tc.states, statusErr: tc.statusErr}
				a := &Agent{Settle: tc.settle}
				want := errRun
				if tc.ok {
					want = nil
				}
				if err := a.runSettled(t.Context(), d, u, tc.verb); err != want {
					t.Errorf("err = %v, want %v", err, want)
				}
				if d.polls != tc.polls {
					t.Errorf("polled %d times, want %d", d.polls, tc.polls)
				}
			})
		})
	}
}
