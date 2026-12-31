package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent/asuser"
	"github.com/pdeslaur/hl/internal/wire"
)

// Snapshotter is a driver reporting units' state in detail, for hlet.
type Snapshotter interface {
	Snapshot(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitSnapshot, error)
}

// ociLabels are the image labels a snapshot keeps: any other may hold
// anything its image's author put there.
var ociLabels = []string{
	"org.opencontainers.image.version",
	"org.opencontainers.image.revision",
	"org.opencontainers.image.source",
	"org.opencontainers.image.created",
}

// unitLabel names the systemd unit running a container quadlet generated.
const unitLabel = "PODMAN_SYSTEMD_UNIT"

const (
	// serviceTimeout bounds all the queries of a service's managers and
	// podman.
	serviceTimeout = 20 * time.Second
	// serviceGrace is how long after serviceTimeout a service's queries may
	// take to end, more than queryWaitDelay. Both together must stay below
	// TimeoutStartSec in hl-snapshot.service.
	serviceGrace = 5 * time.Second
)

// Snapshot reports every service the agent applied, the host's own scope
// aside: its units, from their managers, and its containers, from podman
// as the service's user. What a manager or podman fails to report is in the
// service's errors, not a failure of the snapshot. Each service has its own
// time limit, so one that hangs doesn't hold up the others.
func (a *Agent) Snapshot(ctx context.Context, now time.Time) (*wire.Snapshot, error) {
	m, err := a.Manifest()
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = &wire.Manifest{}
	}
	snap := &wire.Snapshot{Taken: now.UTC(), AgentSHA256: m.AgentSHA256, Services: map[string]wire.ServiceSnapshot{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for scope, applied := range m.Scopes {
		if scope == wire.ScopeHost {
			continue
		}
		wg.Go(func() {
			s := a.limitedSnapshot(ctx, m, scope)
			s.Applied = applied
			mu.Lock()
			snap.Services[scope] = s
			mu.Unlock()
		})
	}
	wg.Wait()
	return snap, nil
}

// limitedSnapshot is snapshotService within serviceTimeout. It gives up on
// queries that outlive it by serviceGrace, as even a killed command can: one
// that another process of its user traces can't be reaped.
func (a *Agent) limitedSnapshot(ctx context.Context, m *wire.Manifest, scope string) wire.ServiceSnapshot {
	ctx, cancel := context.WithTimeout(ctx, serviceTimeout)
	defer cancel()
	done := make(chan wire.ServiceSnapshot, 1)
	go func() { done <- a.snapshotService(ctx, m, scope) }()
	select {
	case s := <-done:
		return s
	case <-time.After(serviceTimeout + serviceGrace):
		s := wire.ServiceSnapshot{Errors: []string{"timed out: a query didn't end when killed"}}
		if m.Users[scope] == scope {
			s.User = scope
		}
		return s
	}
}

// snapshotService reports the scope's units, by manager in manifest order,
// and its users' containers.
func (a *Agent) snapshotService(ctx context.Context, m *wire.Manifest, scope string) wire.ServiceSnapshot {
	var s wire.ServiceSnapshot
	if m.Users[scope] == scope {
		s.User = scope
	}
	managers, units := scopeManagers(m, scope)
	for _, mgr := range managers {
		us, err := a.managerSnapshot(ctx, mgr, units[mgr])
		if err != nil {
			s.Errors = append(s.Errors, err.Error())
			continue
		}
		s.Units = append(s.Units, us...)
	}

	users := slices.Sorted(maps.Keys(m.Users))
	for _, name := range users {
		if m.Users[name] != scope {
			continue
		}
		cs, err := a.containers(ctx, name)
		if err != nil {
			s.Errors = append(s.Errors, fmt.Sprintf("containers of %s: %v", name, err))
			continue
		}
		s.Containers = append(s.Containers, cs...)
	}
	return s
}

func (a *Agent) managerSnapshot(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitSnapshot, error) {
	d, err := a.driver(m.Init)
	if err != nil {
		return nil, err
	}
	sn, ok := d.(Snapshotter)
	if !ok {
		return nil, fmt.Errorf("%s doesn't report units in detail", m.Init)
	}
	us, err := sn.Snapshot(ctx, m, units)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", managerName(m), err)
	}
	return us, nil
}

// inspected is the part of podman inspect's output a snapshot reads. Only
// these fields are decoded: a field podman adds never reaches the snapshot.
type inspected struct {
	Name         string
	ImageName    string
	Image        string
	ImageDigest  string
	RestartCount int
	State        struct {
		Status     string
		StartedAt  time.Time
		FinishedAt time.Time
		ExitCode   int
		OOMKilled  bool
		CgroupPath string
		Health     *struct {
			Status        string
			FailingStreak int
			// Log is decoded for each check's exit code alone, never its
			// output.
			Log []struct{ ExitCode int }
		}
	}
	Config struct {
		User   string
		Labels map[string]string
	}
	HostConfig struct {
		CapAdd         []string
		CapDrop        []string
		ReadonlyRootfs bool
	}
}

// containers reports the containers of user name, as podman, run as that
// user, inspects them.
func (a *Agent) containers(ctx context.Context, name string) ([]wire.ContainerSnapshot, error) {
	cmd, args, err := asuser.Setpriv(a.System.LookupUser, name, "podman", "ps", "--all", "--format", "{{.ID}}")
	if err != nil {
		return nil, err
	}
	out, err := a.System.Query(ctx, cmd, args...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}
	cmd, args, err = asuser.Setpriv(a.System.LookupUser, name, append([]string{"podman", "inspect", "--type", "container"}, ids...)...)
	if err != nil {
		return nil, err
	}
	out, err = a.System.Query(ctx, cmd, args...)
	if err != nil {
		return nil, err
	}
	// Counted before they are decoded: an empty container takes two bytes of
	// output, but hundreds in memory and in the snapshot.
	var ins []json.RawMessage
	if err := json.Unmarshal(out, &ins); err != nil {
		return nil, fmt.Errorf("podman inspect: %w", err)
	}
	if len(ins) != len(ids) {
		return nil, fmt.Errorf("podman inspect: %d containers for %d ids", len(ins), len(ids))
	}
	cs := make([]wire.ContainerSnapshot, len(ins))
	for i, b := range ins {
		var in inspected
		if err := json.Unmarshal(b, &in); err != nil {
			return nil, fmt.Errorf("podman inspect: %w", err)
		}
		cs[i] = in.snapshot()
	}
	slices.SortFunc(cs, func(a, b wire.ContainerSnapshot) int { return strings.Compare(a.Name, b.Name) })
	return cs, nil
}

func (in inspected) snapshot() wire.ContainerSnapshot {
	c := wire.ContainerSnapshot{
		Name:       in.Name,
		Unit:       in.Config.Labels[unitLabel],
		State:      in.State.Status,
		StartedAt:  in.State.StartedAt.UTC(),
		FinishedAt: in.State.FinishedAt.UTC(),
		ExitCode:   in.State.ExitCode,
		OOMKilled:  in.State.OOMKilled,
		Restarts:   in.RestartCount,
		Image:      in.ImageName,
		ImageID:    in.Image,
		Digest:     in.ImageDigest,
		CgroupPath: in.State.CgroupPath,
		User:       in.Config.User,
		CapAdd:     in.HostConfig.CapAdd,
		CapDrop:    in.HostConfig.CapDrop,
		ReadOnly:   in.HostConfig.ReadonlyRootfs,
	}
	if c.StartedAt.Year() <= 1 {
		c.StartedAt = time.Time{}
	}
	if c.FinishedAt.Year() <= 1 {
		c.FinishedAt = time.Time{}
	}
	for _, k := range ociLabels {
		if v, ok := in.Config.Labels[k]; ok {
			if c.Labels == nil {
				c.Labels = map[string]string{}
			}
			c.Labels[k] = v
		}
	}
	if h := in.State.Health; h != nil && h.Status != "" {
		c.Health = &wire.HealthSnapshot{Status: h.Status, FailingStreak: h.FailingStreak}
		if n := len(h.Log); n > 0 {
			code := h.Log[n-1].ExitCode
			c.Health.LastExitCode = &code
		}
	}
	return c
}

// WriteSnapshot writes snap to path, replacing it whole: readable by root
// and the group of path's directory alone, such as /run/hlet's hlet.
func WriteSnapshot(path string, snap *wire.Snapshot) error {
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o640); err != nil {
		f.Close()
		return err
	}
	if _, gid, ok := fileOwner(info); ok && os.Geteuid() == 0 {
		if err := f.Chown(0, gid); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
