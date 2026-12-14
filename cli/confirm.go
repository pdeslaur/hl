package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
)

// errNoTerminal is an apply without --yes and without a terminal to confirm on.
var errNoTerminal = errors.New("no terminal to confirm the plan on: pass --yes to apply without one")

// planAndApply applies to hosts with apply, concurrently. Unless yes, it
// first plans them with plan, which reports whether a host would change, and
// asks whether to go on: it stops there when nothing would change, the plans
// failed or the answer is no.
func planAndApply(ctx context.Context, w io.Writer, hosts []string, yes bool, ask func() bool,
	plan func(host string, out io.Writer) (bool, error), apply func(host string, out io.Writer) error) error {
	if !yes {
		var changed atomic.Bool
		err := eachHost(ctx, hosts, func(h string, out io.Writer) error {
			c, err := plan(h, out)
			if c {
				changed.Store(true)
			}
			return err
		})
		if err != nil {
			return err
		}
		if !changed.Load() {
			fmt.Fprintln(w, "No changes.")
			return nil
		}
		if !ask() {
			fmt.Fprintln(w, "Not applied.")
			return nil
		}
	}
	return eachHost(ctx, hosts, apply)
}

// askApply asks on the terminal whether to apply the plans printed above.
func askApply() bool {
	return confirm("Apply these changes?")
}

// sessions keeps each host's session across the plan and the apply: each
// connection signs once, which a security key asks a touch for.
type sessions struct {
	cfg *config
	d   *deploy.Deployer
	s   *spec.Spec

	mu     sync.Mutex
	open   map[string]*deploy.Session
	closes []func()
}

func newSessions(cfg *config, d *deploy.Deployer, s *spec.Spec) *sessions {
	return &sessions{cfg: cfg, d: d, s: s, open: map[string]*deploy.Session{}}
}

// get returns host's session, connecting the first time.
func (ss *sessions) get(ctx context.Context, host string) (*deploy.Session, error) {
	ss.mu.Lock()
	sess, ok := ss.open[host]
	ss.mu.Unlock()
	if ok {
		return sess, nil
	}
	sess, closeSess, err := openSession(ctx, ss.cfg, ss.d, ss.s, host)
	if err != nil {
		return nil, err
	}
	ss.mu.Lock()
	ss.open[host] = sess
	ss.closes = append(ss.closes, closeSess)
	ss.mu.Unlock()
	return sess, nil
}

// close closes every session.
func (ss *sessions) close() {
	for _, c := range ss.closes {
		c()
	}
}
