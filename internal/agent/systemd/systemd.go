// Package systemd drives the systemd system manager and service users'
// managers.
package systemd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Driver runs systemctl through Exec, and through Output when it needs
// systemctl's output.
type Driver struct {
	Exec   func(ctx context.Context, name string, args ...string) error
	Output func(ctx context.Context, name string, args ...string) ([]byte, error)
	// LookupUser returns the ids a user's manager is queried as.
	LookupUser func(name string) (uid, gid int, ok bool, err error)
}

// args selects the manager: a user's through `--user -M <user>@.host`, which
// needs no session of that user.
func args(m bundle.Manager, rest ...string) []string {
	var a []string
	if m.User != "" {
		a = append(a, "--user", "-M", m.User+"@.host")
	}
	return append(a, rest...)
}

// query runs systemctl in manager m for its output, as a user manager's own
// user: -M would open a PAM session for each call.
func (d Driver) query(ctx context.Context, m bundle.Manager, rest ...string) ([]byte, error) {
	if m.User == "" {
		return d.Output(ctx, "systemctl", rest...)
	}
	uid, gid, ok, err := d.LookupUser(m.User)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no user %s", m.User)
	}
	return d.Output(ctx, "setpriv", append([]string{
		"--reuid=" + strconv.Itoa(uid), "--regid=" + strconv.Itoa(gid), "--init-groups", "--reset-env", "--",
		"env", "-C", "/", fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
		"systemctl", "--user",
	}, rest...)...)
}

// Run runs `systemctl <verb> <unit>` in the unit's manager. Enabling and
// disabling skip the daemon-reload systemctl would otherwise run each time:
// the agent reloads each manager whose unit files changed itself, once, and a
// reload of the system manager takes it half a second, during which no other
// request runs.
func (d Driver) Run(ctx context.Context, u bundle.Unit, verb string) error {
	rest := []string{verb, u.Name}
	if verb == "enable" || verb == "disable" {
		rest = []string{verb, "--no-reload", u.Name}
	}
	if err := d.Exec(ctx, "systemctl", args(u.Manager, rest...)...); err != nil {
		return err
	}
	clog.FromContext(ctx).Info("systemctl", "unit", u.Name, "verb", verb, "user", u.Manager.User)
	return nil
}

// Reload runs daemon-reload in the manager.
func (d Driver) Reload(ctx context.Context, m bundle.Manager) error {
	if err := d.Exec(ctx, "systemctl", args(m, "daemon-reload")...); err != nil {
		return err
	}
	clog.FromContext(ctx).Info("systemctl daemon-reload", "user", m.User)
	return nil
}

// Status reports the state of units in manager m. A user manager runs only
// its service's units, so its other failed units are reported too, marked
// undeclared: quadlet generates container units no bundle declares.
func (d Driver) Status(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	shown, err := d.show(ctx, m, units, "Id,ActiveState,SubState")
	if err != nil || len(shown) == 0 {
		return nil, err
	}
	statuses := make([]wire.UnitStatus, len(shown))
	for i, u := range shown {
		statuses[i] = wire.UnitStatus{
			Name:       u.name,
			Manager:    m,
			Active:     u.props["ActiveState"],
			Sub:        u.props["SubState"],
			Undeclared: u.undeclared,
		}
	}
	return statuses, nil
}

// snapshotProperties are the properties Snapshot reads, Id first.
const snapshotProperties = "Id,ActiveState,SubState,StateChangeTimestamp,NRestarts,Result,ExecMainStatus"

// Snapshot reports the state of units in manager m for hlet: since when, how
// often systemd restarted them, and how their last run ended.
// A user manager runs only its service's units, so its other failed units
// are reported too, marked undeclared, as Status reports them.
func (d Driver) Snapshot(ctx context.Context, m bundle.Manager, declared []string) ([]wire.UnitSnapshot, error) {
	shown, err := d.show(ctx, m, declared, snapshotProperties, "--timestamp=unix")
	if err != nil || len(shown) == 0 {
		return nil, err
	}
	snaps := make([]wire.UnitSnapshot, len(shown))
	for i, u := range shown {
		since, err := unixTimestamp(u.props["StateChangeTimestamp"])
		if err != nil {
			return nil, fmt.Errorf("%s: StateChangeTimestamp: %w", u.name, err)
		}
		snaps[i] = wire.UnitSnapshot{
			Name:       u.name,
			Manager:    m,
			Active:     u.props["ActiveState"],
			Sub:        u.props["SubState"],
			Since:      since,
			Restarts:   atoi(u.props["NRestarts"]),
			Result:     u.props["Result"],
			ExitStatus: atoi(u.props["ExecMainStatus"]),
			Undeclared: u.undeclared,
		}
	}
	return snaps, nil
}

// unitProps holds the properties systemctl show printed for a unit.
type unitProps struct {
	name       string
	props      map[string]string
	undeclared bool
}

// show reads properties, comma-separated, of the declared units in manager m,
// then of its failed units that aren't declared. flags go before the verb.
func (d Driver) show(ctx context.Context, m bundle.Manager, declared []string, properties string, flags ...string) ([]unitProps, error) {
	undeclared, err := d.failedUndeclared(ctx, m, declared)
	if err != nil {
		return nil, err
	}
	names := slices.Concat(declared, undeclared)
	if len(names) == 0 {
		return nil, nil
	}
	out, err := d.query(ctx, m, slices.Concat(flags, []string{"show", "--property=" + properties, "--"}, names)...)
	if err != nil {
		return nil, err
	}
	// show prints one block of properties per unit, in order, separated by
	// blank lines.
	blocks := strings.Split(strings.TrimSpace(string(out)), "\n\n")
	if len(blocks) != len(names) {
		return nil, fmt.Errorf("systemctl show: %d blocks for %d units", len(blocks), len(names))
	}
	units := make([]unitProps, len(names))
	for i, block := range blocks {
		props := map[string]string{}
		for line := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			props[k] = v
		}
		units[i] = unitProps{name: names[i], props: props, undeclared: i >= len(declared)}
	}
	return units, nil
}

// unixTimestamp parses a timestamp systemctl --timestamp=unix prints, @<seconds>;
// empty for a unit that never changed state.
func unixTimestamp(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	s, ok := strings.CutPrefix(v, "@")
	if !ok {
		return time.Time{}, fmt.Errorf("%q isn't @<seconds>", v)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(n, 0).UTC(), nil
}

// atoi returns v as an int, or 0: systemd prints [not set] for a property
// without a value.
func atoi(v string) int {
	n, _ := strconv.Atoi(v)
	return n
}

// failedUndeclared returns the failed units of user manager m that aren't
// among declared, or none for the system manager, which runs every scope's
// units: quadlet generates container units no bundle declares, which stay
// failed once the spec drops their container.
func (d Driver) failedUndeclared(ctx context.Context, m bundle.Manager, declared []string) ([]string, error) {
	if m.User == "" {
		return nil, nil
	}
	out, err := d.query(ctx, m, "list-units", "--state=failed", "--plain", "--no-legend", "--full")
	if err != nil {
		return nil, err
	}
	var failed []string
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) > 0 && !slices.Contains(declared, f[0]) {
			failed = append(failed, f[0])
		}
	}
	return failed, nil
}
