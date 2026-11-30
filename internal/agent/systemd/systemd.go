// Package systemd drives the systemd system manager and service users'
// managers.
package systemd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Driver runs systemctl through Exec, and through Output when it needs
// systemctl's output.
type Driver struct {
	Exec   func(ctx context.Context, name string, args ...string) error
	Output func(ctx context.Context, name string, args ...string) ([]byte, error)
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
	names := slices.Clone(units)
	declared := map[string]bool{}
	for _, u := range units {
		declared[u] = true
	}
	if m.User != "" {
		out, err := d.Output(ctx, "systemctl", args(m, "list-units", "--state=failed", "--plain", "--no-legend", "--full")...)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(out)) {
			if f := strings.Fields(line); len(f) > 0 && !declared[f[0]] {
				names = append(names, f[0])
			}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}

	out, err := d.Output(ctx, "systemctl", args(m, append([]string{"show", "--property=Id,ActiveState,SubState", "--"}, names...)...)...)
	if err != nil {
		return nil, err
	}
	// show prints one block of properties per unit, in order, separated by
	// blank lines.
	blocks := strings.Split(strings.TrimSpace(string(out)), "\n\n")
	if len(blocks) != len(names) {
		return nil, fmt.Errorf("systemctl show: %d blocks for %d units", len(blocks), len(names))
	}
	statuses := make([]wire.UnitStatus, len(names))
	for i, block := range blocks {
		props := map[string]string{}
		for line := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			props[k] = v
		}
		statuses[i] = wire.UnitStatus{
			Name:       names[i],
			Manager:    m,
			Active:     props["ActiveState"],
			Sub:        props["SubState"],
			Undeclared: !declared[names[i]],
		}
	}
	return statuses, nil
}
