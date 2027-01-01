package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// waitDriver reports each poll's next states of the container units, by name,
// staying at the last, or err if it's set. Each poll calls polled.
type waitDriver struct {
	Driver
	states map[string][]wire.UnitSnapshot
	err    error
	polls  int
	polled func()
}

func (d *waitDriver) Snapshot(_ context.Context, m bundle.Manager, units []string) ([]wire.UnitSnapshot, error) {
	d.polls++
	d.polled()
	if d.err != nil {
		return nil, d.err
	}
	// A user manager reports its other failed units too.
	out := []wire.UnitSnapshot{{Name: "svc-old.service", Manager: m, Active: "failed", Undeclared: true}}
	for _, name := range units {
		states := d.states[name]
		u := states[min(d.polls, len(states))-1]
		u.Name, u.Manager = name, m
		out = append(out, u)
	}
	return out, nil
}

func TestWait(t *testing.T) {
	up := wire.UnitSnapshot{Active: "active", Sub: "running"}
	starting := wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}
	queued := wire.UnitSnapshot{Active: "inactive", Sub: "dead", Job: 8}
	failedQueued := wire.UnitSnapshot{Active: "failed", Sub: "failed", Job: 8}
	failed := wire.UnitSnapshot{Active: "failed", Sub: "failed"}
	retried := wire.UnitSnapshot{Active: "activating", Sub: "auto-restart"}
	retrying := wire.UnitSnapshot{Active: "activating", Sub: "start", Restarts: 1, Job: 7}
	stopped := wire.UnitSnapshot{Active: "inactive", Sub: "dead"}
	errStatus := errors.New("connection refused")

	for _, tc := range []struct {
		name     string
		app, vpn []wire.UnitSnapshot
		err      error
		want     time.Duration
	}{
		{name: "up already", app: []wire.UnitSnapshot{up}, vpn: []wire.UnitSnapshot{up}},
		{name: "starts late", app: []wire.UnitSnapshot{starting, starting, up}, vpn: []wire.UnitSnapshot{up}, want: 2 * time.Second},
		{name: "waits for another", app: []wire.UnitSnapshot{queued, queued, starting, up}, vpn: []wire.UnitSnapshot{starting, up}, want: 3 * time.Second},
		{name: "failed before the restart", app: []wire.UnitSnapshot{failedQueued, starting, up}, vpn: []wire.UnitSnapshot{up}, want: 2 * time.Second},
		{name: "crashes", app: []wire.UnitSnapshot{starting, retried}, vpn: []wire.UnitSnapshot{up}, want: time.Second},
		{name: "crashes while another starts", app: []wire.UnitSnapshot{starting}, vpn: []wire.UnitSnapshot{starting, retried}, want: time.Second},
		{name: "being retried", app: []wire.UnitSnapshot{starting, retrying}, vpn: []wire.UnitSnapshot{starting}, want: time.Second},
		{name: "fails", app: []wire.UnitSnapshot{starting, failed}, vpn: []wire.UnitSnapshot{starting}, want: time.Second},
		{name: "stopped meanwhile", app: []wire.UnitSnapshot{starting, stopped}, vpn: []wire.UnitSnapshot{stopped}, want: time.Second},
		{name: "never ready", app: []wire.UnitSnapshot{starting}, vpn: []wire.UnitSnapshot{up}, want: waitLimit},
		{name: "state unknown", err: errStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			writeWaitManifest(t, fx)
			synctest.Test(t, func(t *testing.T) {
				d := &waitDriver{states: map[string][]wire.UnitSnapshot{"svc-app.service": tc.app, "svc-vpn.service": tc.vpn}, err: tc.err}
				d.polled = func() {
					unlock, err := fx.agent.lock()
					if err != nil {
						t.Errorf("the lock isn't free during the wait: %v", err)
						return
					}
					unlock()
				}
				fx.agent.Drivers[bundle.Systemd] = d
				start := time.Now()
				if err := fx.agent.Wait(t.Context(), "svc"); !errors.Is(err, tc.err) {
					t.Errorf("err = %v, want %v", err, tc.err)
				}
				if got := time.Since(start); got != tc.want {
					t.Errorf("waited %s, want %s", got, tc.want)
				}
				if d.polls == 0 {
					t.Error("it never asked for the units' states")
				}
			})
		})
	}
}

// writeWaitManifest records svc's pod, containers and timer, and another
// service's container. waitDriver has states for svc's containers alone, so it
// panics when asked for any other unit.
func writeWaitManifest(t *testing.T, fx *fixture) {
	t.Helper()
	mgr := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	b, err := json.Marshal(wire.Manifest{Version: wire.ManifestVersion, Units: []wire.ManifestUnit{
		{Name: "svc-pod.service", Manager: mgr, Main: true, Scope: "svc"},
		{Name: "podman-auto-update.timer", Manager: mgr, Scope: "svc"},
		{Name: "svc-app.service", Manager: mgr, PartOf: "svc-pod.service", Scope: "svc"},
		{Name: "svc-vpn.service", Manager: mgr, PartOf: "svc-pod.service", Scope: "svc"},
		{Name: "web-app.service", Manager: bundle.Manager{Init: bundle.Systemd, User: "web"}, PartOf: "web-pod.service", Scope: "web"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	path := fx.agent.manifestPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
