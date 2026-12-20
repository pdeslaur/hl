package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pdeslaur/hl/bundle"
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

// Snapshot reports every service the agent applied, the host's own scope
// aside: its units, from their managers, and its containers, from podman
// as the service's user. What a manager or podman fails to report is in the
// service's errors, not a failure of the snapshot.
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
			s := a.snapshotService(ctx, m, scope)
			s.Applied = applied
			mu.Lock()
			snap.Services[scope] = s
			mu.Unlock()
		})
	}
	wg.Wait()
	return snap, nil
}

// snapshotService reports the scope's units, by manager in manifest order,
// and its users' containers.
func (a *Agent) snapshotService(ctx context.Context, m *wire.Manifest, scope string) wire.ServiceSnapshot {
	var s wire.ServiceSnapshot
	if m.Users[scope] == scope {
		s.User = scope
	}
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
		who := string(m.Init)
		if m.User != "" {
			who += " manager of " + m.User
		}
		return nil, fmt.Errorf("%s: %w", who, err)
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
	uid, gid, ok, err := a.System.LookupUser(name)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no user %s", name)
	}
	cmd, args := snapshotPodman(uid, gid, "ps", "--all", "--format", "{{.ID}}")
	out, err := a.System.Command(ctx, nil, cmd, args...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}
	cmd, args = snapshotPodman(uid, gid, append([]string{"inspect", "--type", "container"}, ids...)...)
	out, err = a.System.Command(ctx, nil, cmd, args...)
	if err != nil {
		return nil, err
	}
	var ins []inspected
	if err := json.Unmarshal(out, &ins); err != nil {
		return nil, fmt.Errorf("podman inspect: %w", err)
	}
	cs := make([]wire.ContainerSnapshot, len(ins))
	for i, in := range ins {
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

// snapshotPodman returns the command running podman as the user with uid
// and gid, from /, which every user may enter, through setpriv rather than
// runuser: runuser opens a PAM session, whose two journal lines for each of
// a snapshot's podman calls, every minute, would outweigh the host's other
// logs. --reset-env sets HOME, USER and PATH from the user's passwd entry, as
// rootless podman finds its containers under HOME.
func snapshotPodman(uid, gid int, args ...string) (string, []string) {
	return "setpriv", append([]string{
		"--reuid=" + strconv.Itoa(uid), "--regid=" + strconv.Itoa(gid), "--init-groups", "--reset-env", "--",
		"env", "-C", "/", fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
		"podman",
	}, args...)
}
