// Package initd drives BusyBox init scripts in /etc/init.d.
package initd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Driver runs <bundle.InitDDir>/<unit> <verb>. Scripts must implement
// status, exiting 0 when what they start is running: a script without it
// exits 0 for any verb, and would always look active.
type Driver struct {
	// Root prefixes bundle.InitDDir: "/" on a host, a temp dir in tests.
	Root string
}

// Run runs the unit's script with verb as its argument. Enabling and
// disabling do nothing: a script is enabled by existing.
func (d Driver) Run(ctx context.Context, u bundle.Unit, verb string) error {
	if verb == "enable" || verb == "disable" {
		return nil
	}
	cmd := exec.CommandContext(ctx, filepath.Join(d.Root, bundle.InitDDir, u.Name), verb)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	// Scripts may leave daemons behind; don't wait on them if they keep the
	// output open.
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	log := clog.FromContext(ctx).With("unit", u.Name, "verb", verb)
	if s := strings.TrimSpace(out.String()); s != "" {
		log = log.With("output", s)
	}
	if err != nil {
		log.Error("init script failed", "error", err)
		return fmt.Errorf("%s: %w", cmd.Path, err)
	}
	log.Info("ran init script")
	return nil
}

// Reload does nothing: init reads scripts when it runs them.
func (Driver) Reload(context.Context, bundle.Manager) error { return nil }

// Status runs each unit's script with status.
func (d Driver) Status(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error) {
	statuses := make([]wire.UnitStatus, len(units))
	for i, u := range units {
		cmd := exec.CommandContext(ctx, filepath.Join(d.Root, bundle.InitDDir, u), "status")
		cmd.WaitDelay = 5 * time.Second
		active := "active"
		if err := cmd.Run(); err != nil {
			if _, ok := errors.AsType[*exec.ExitError](err); !ok {
				return nil, fmt.Errorf("%s: %w", cmd.Path, err)
			}
			active = "inactive"
		}
		statuses[i] = wire.UnitStatus{Name: u, Manager: m, Active: active}
	}
	return statuses, nil
}
