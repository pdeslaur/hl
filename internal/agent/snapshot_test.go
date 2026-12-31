package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// cannedSystem answers queries with canned output keyed by the command.
type cannedSystem struct {
	System
	users map[string]int
	out   map[string]string
	// hang holds the queries that block until their context is done, and
	// stuck those that block until the channel closes, whatever their context.
	hang  map[string]bool
	stuck map[string]chan struct{}
}

func (c cannedSystem) LookupUser(name string) (int, int, bool, error) {
	uid, ok := c.users[name]
	return uid, uid, ok, nil
}

func (c cannedSystem) Query(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	if c.hang[cmd] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if ch := c.stuck[cmd]; ch != nil {
		<-ch
		return nil, fmt.Errorf("stuck")
	}
	out, ok := c.out[cmd]
	if !ok {
		return nil, fmt.Errorf("unexpected command %s", cmd)
	}
	return []byte(out), nil
}

// snapshotDriver reports every unit active, or fails for user fail.
type snapshotDriver struct{ Driver }

func (snapshotDriver) Snapshot(_ context.Context, m bundle.Manager, units []string) ([]wire.UnitSnapshot, error) {
	if m.User == "fail" {
		return nil, fmt.Errorf("no manager")
	}
	var out []wire.UnitSnapshot
	for _, u := range units {
		out = append(out, wire.UnitSnapshot{Name: u, Manager: m, Active: "active"})
	}
	return out, nil
}

// inspectSvc is podman inspect's output for svc's container, with what a
// snapshot must leave out: an environment, mounts, a command, labels beyond
// the OCI ones it keeps, and a health check's output.
const inspectSvc = `[{
	"Name": "svc-app",
	"ImageName": "ghcr.io/example/app:latest",
	"Image": "1111",
	"ImageDigest": "sha256:2222",
	"RestartCount": 3,
	"State": {
		"Status": "running",
		"StartedAt": "2026-12-12T17:12:58.051799956-08:00",
		"FinishedAt": "0001-01-01T00:00:00Z",
		"ExitCode": 0,
		"OOMKilled": true,
		"CgroupPath": "/user.slice/user-2000.slice/user@2000.service/app.slice/svc-app.service/libpod-payload-abc",
		"Health": {"Status": "healthy", "FailingStreak": 0, "Log": [
			{"ExitCode": 1, "Output": "LEAKED-HEALTH-1"},
			{"ExitCode": 0, "Output": "LEAKED-HEALTH-2"}
		]}
	},
	"Config": {
		"User": "10001",
		"Env": ["PASSWORD=LEAKED-ENV"],
		"Cmd": ["--token", "LEAKED-CMD"],
		"Labels": {
			"PODMAN_SYSTEMD_UNIT": "svc-app.service",
			"org.opencontainers.image.version": "1.2.3",
			"org.opencontainers.image.source": "https://github.com/example/app",
			"com.example.secret": "LEAKED-LABEL"
		}
	},
	"Mounts": [{"Source": "/home/svc/LEAKED-MOUNT"}],
	"HostConfig": {"CapAdd": ["NET_BIND_SERVICE"], "CapDrop": ["ALL"], "ReadonlyRootfs": true}
}]`

func TestSnapshot(t *testing.T) {
	fx := newFixture(t)
	applied := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	system := bundle.Manager{Init: bundle.Systemd}
	svcUser := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	m := wire.Manifest{
		Version:     wire.ManifestVersion,
		AgentSHA256: "agent-sha",
		Scopes:      map[string]time.Time{wire.ScopeHost: applied, "svc": applied, "broken": applied, "files": applied},
		Units: []wire.ManifestUnit{
			{Name: "chrony.service", Manager: system, Scope: wire.ScopeHost},
			{Name: "svc-pod.service", Manager: svcUser, Scope: "svc"},
			{Name: "svc-backup.timer", Manager: system, Scope: "svc"},
			{Name: "broken-pod.service", Manager: bundle.Manager{Init: bundle.Systemd, User: "fail"}, Scope: "broken"},
		},
		Users: map[string]string{"svc": "svc", "broken": "broken"},
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	fx.write("/state/manifest.json", string(b), 0o600)

	podman := podmanAs(2000)
	fx.agent.System = cannedSystem{
		users: map[string]int{"svc": 2000},
		out: map[string]string{
			podman + " ps --all --format {{.ID}}":    "abc\n",
			podman + " inspect --type container abc": inspectSvc,
		},
	}
	fx.agent.Drivers[bundle.Systemd] = snapshotDriver{}

	now := time.Date(2026, 12, 12, 18, 0, 0, 0, time.FixedZone("PST", -8*3600))
	snap, err := fx.agent.Snapshot(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	assertJSON(t, "snapshot", snap, &wire.Snapshot{
		Taken:       now.UTC(),
		AgentSHA256: "agent-sha",
		Services: map[string]wire.ServiceSnapshot{
			"svc": {
				Applied: applied,
				User:    "svc",
				Units: []wire.UnitSnapshot{
					{Name: "svc-pod.service", Manager: svcUser, Active: "active"},
					{Name: "svc-backup.timer", Manager: system, Active: "active"},
				},
				Containers: []wire.ContainerSnapshot{{
					Name:       "svc-app",
					Unit:       "svc-app.service",
					State:      "running",
					StartedAt:  time.Date(2026, 12, 13, 1, 12, 58, 51799956, time.UTC),
					OOMKilled:  true,
					Restarts:   3,
					Health:     &wire.HealthSnapshot{Status: "healthy", LastExitCode: &zero},
					Image:      "ghcr.io/example/app:latest",
					ImageID:    "1111",
					Digest:     "sha256:2222",
					Labels:     map[string]string{"org.opencontainers.image.version": "1.2.3", "org.opencontainers.image.source": "https://github.com/example/app"},
					CgroupPath: "/user.slice/user-2000.slice/user@2000.service/app.slice/svc-app.service/libpod-payload-abc",
					User:       "10001",
					CapAdd:     []string{"NET_BIND_SERVICE"},
					CapDrop:    []string{"ALL"},
					ReadOnly:   true,
				}},
			},
			// No user of its own: it only places files for another service.
			"files": {Applied: applied},
			// Its manager and its user fail: the snapshot reports both.
			"broken": {
				Applied: applied,
				User:    "broken",
				Errors:  []string{"systemd manager of fail: no manager", "containers of broken: no user broken"},
			},
		},
	})

	out, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "LEAKED") {
		t.Errorf("snapshot holds what it must leave out:\n%s", out)
	}
}

// podmanAs is how the snapshot runs podman as the user with uid.
func podmanAs(uid int) string {
	return fmt.Sprintf("setpriv --reuid=%[1]d --regid=%[1]d --init-groups --reset-env -- env -C / XDG_RUNTIME_DIR=/run/user/%[1]d podman", uid)
}

// A service whose podman misbehaves gets an error, and the others their
// report, before hl-snapshot.service's TimeoutStartSec.
func TestSnapshotLimitsEachService(t *testing.T) {
	const ps, inspect = " ps --all --format {{.ID}}", " inspect --type container abc"
	bad := podmanAs(2001)
	for _, tt := range []struct {
		name    string
		system  cannedSystem
		took    time.Duration
		wantErr string
		// units is whether the service's units are still reported.
		units bool
	}{
		{"hangs", cannedSystem{hang: map[string]bool{bad + ps: true}},
			serviceTimeout, "containers of bad: context deadline exceeded", true},
		{"outlives its kill", cannedSystem{stuck: map[string]chan struct{}{bad + ps: make(chan struct{})}},
			serviceTimeout + serviceGrace, "timed out: a query didn't end when killed", false},
		{"makes up containers", cannedSystem{out: map[string]string{bad + ps: "abc\n", bad + inspect: "[{},{},{}]"}},
			0, "containers of bad: podman inspect: 3 containers for 1 ids", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			applied := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
			m := wire.Manifest{
				Version: wire.ManifestVersion,
				Scopes:  map[string]time.Time{"svc": applied, "bad": applied},
				Units: []wire.ManifestUnit{
					{Name: "svc-pod.service", Manager: bundle.Manager{Init: bundle.Systemd, User: "svc"}, Scope: "svc"},
					{Name: "bad-pod.service", Manager: bundle.Manager{Init: bundle.Systemd, User: "bad"}, Scope: "bad"},
				},
				Users: map[string]string{"svc": "svc", "bad": "bad"},
			}
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			fx.write("/state/manifest.json", string(b), 0o600)
			sys := tt.system
			sys.users = map[string]int{"svc": 2000, "bad": 2001}
			if sys.out == nil {
				sys.out = map[string]string{}
			}
			sys.out[podmanAs(2000)+ps] = "abc\n"
			sys.out[podmanAs(2000)+inspect] = inspectSvc
			fx.agent.Drivers[bundle.Systemd] = snapshotDriver{}

			synctest.Test(t, func(t *testing.T) {
				// Channels a bubble waits on must be made in it.
				for cmd := range sys.stuck {
					ch := make(chan struct{})
					sys.stuck[cmd] = ch
					defer close(ch)
				}
				fx.agent.System = sys
				start := time.Now()
				snap, err := fx.agent.Snapshot(t.Context(), start)
				if err != nil {
					t.Fatal(err)
				}
				if took := time.Since(start); took != tt.took {
					t.Errorf("took %s, want %s", took, tt.took)
				}
				svc := snap.Services["svc"]
				if len(svc.Units) != 1 || len(svc.Containers) != 1 || len(svc.Errors) != 0 {
					t.Errorf("svc = %+v, want its unit and container, and no error", svc)
				}
				want := wire.ServiceSnapshot{Applied: applied, User: "bad", Errors: []string{tt.wantErr}}
				if tt.units {
					want.Units = []wire.UnitSnapshot{{Name: "bad-pod.service", Manager: m.Units[1].Manager, Active: "active"}}
				}
				assertJSON(t, "bad", snap.Services["bad"], want)
			})
		})
	}
}

func TestWriteSnapshot(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "snapshot.json")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := &wire.Snapshot{Taken: time.Unix(0, 0).UTC(), Services: map[string]wire.ServiceSnapshot{}}
	if err := WriteSnapshot(p, snap); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Errorf("mode = %o, want 640", mode)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"taken":"1970-01-01T00:00:00Z","services":{}}`+"\n"; got != want {
		t.Errorf("snapshot.json = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("%s holds %d entries, want snapshot.json alone", dir, len(entries))
	}
}

// assertJSON compares got and want as JSON, which a snapshot is written as.
func assertJSON[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(g) != string(w) {
		t.Errorf("%s:\n got %s\nwant %s", what, g, w)
	}
}
