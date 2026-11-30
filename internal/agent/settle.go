package agent

import (
	"context"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/internal/bundle"
)

// runSettled runs verb, and when starting or restarting the unit fails, waits up
// to a.Settle for its manager's restarts to bring it up. Hosts apply
// concurrently, so what a unit needs may be restarting on another host: a
// container exits then, and systemd starts it again every RestartSec until
// it's back.
func (a *Agent) runSettled(ctx context.Context, d Driver, u bundle.Unit, verb string) error {
	err := d.Run(ctx, u, verb)
	if err == nil || (verb != "start" && verb != "restart") || a.Settle <= 0 {
		return err
	}
	if !a.settled(ctx, d, u) {
		return err
	}
	clog.FromContext(ctx).Warn("came up after failing to start", "unit", u.Name, "verb", verb, "user", u.Manager.User, "error", err)
	return nil
}

// settled polls the unit's state for up to a.Settle, every thirtieth of it,
// reporting whether it became active. It stops early once the unit is
// neither active nor activating: its manager gave up, or won't restart it.
func (a *Agent) settled(ctx context.Context, d Driver, u bundle.Unit) bool {
	ctx, cancel := context.WithTimeout(ctx, a.Settle)
	defer cancel()
	tick := time.NewTicker(a.Settle / 30)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
		statuses, err := d.Status(ctx, u.Manager, []string{u.Name})
		if err != nil {
			return false
		}
		for _, s := range statuses {
			if s.Name != u.Name {
				continue
			}
			switch s.Active {
			case "active":
				return true
			case "activating":
			default:
				return false
			}
		}
	}
}
