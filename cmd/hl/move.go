package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/compile"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules/backup"
)

func moveCmd(cfg *config) *cobra.Command {
	var dryRun, oldHostGone, discardData bool
	cmd := &cobra.Command{
		Use:   "move <service>",
		Short: "Move a service, with its data, to the host the spec places it on",
		Long: `Move a service, with its data, to the host the spec places it on,
from the one it runs on. Change its host in the spec first.

On the old host, the service's pod is stopped and its backup run, so the
snapshot is consistent; then the service is removed, as hl remove
does, which deletes its macvlan before its MAC appears on the new host.
Its user, home and volumes stay there until hl remove --purge.
On the new host, the service is applied without starting its pod, its
volumes are restored from the latest snapshot, and the pod starts.

If the backup fails, the pod stays stopped on the old host; hl service
restart starts it again. If the restore fails, the pod stays stopped on the
new host; hl restore retries it.

--old-host-gone skips the old host, for one that died: the new host restores
the latest snapshot, at most about 6 hours old. Once the old host is back,
hl remove cleans it up.

A service with volumes no backup holds, one without a backup, is refused:
--discard-data moves it without them, leaving them on the old host.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			name := args[0]
			to, err := serviceHost(s, name)
			if err != nil {
				return err
			}
			b, err := compile.Service(s, name)
			if err != nil {
				return err
			}
			unbacked, err := compile.Unbacked(s, name)
			if err != nil {
				return err
			}
			if len(unbacked) > 0 && !discardData {
				return fmt.Errorf("no backup holds %s's volumes %v, which moving would leave behind on the old host: back them up, or move it without them with --discard-data", name, unbacked)
			}
			// A service whose volumes backups don't hold has no data to move.
			withData := slices.ContainsFunc(b.Files, func(f bundle.File) bool { return f.Path == backup.RestoreUnitFile(name) })
			d := deployer(cfg)
			if !oldHostGone {
				from, err := runningHost(ctx, cfg, d, s, name, to)
				if err != nil {
					return err
				}
				if err := leave(ctx, cfg, d, s, from, name, withData, dryRun); err != nil {
					return err
				}
			}
			return arrive(ctx, cfg, d, s, b, withData, dryRun)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what moving would change, without changing anything")
	cmd.Flags().BoolVar(&oldHostGone, "old-host-gone", false, "skip the old host and restore the latest snapshot")
	cmd.Flags().BoolVar(&discardData, "discard-data", false, "move a service whose volumes no backup holds, leaving them behind")
	return cmd
}

// runningHost returns the one host other than to that the service is on.
func runningHost(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, name, to string) (string, error) {
	hosts, err := removalHosts(s, name)
	if err != nil {
		return "", err
	}
	var mu sync.Mutex
	var found []string
	err = eachHost(ctx, hosts, func(h string, _ io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			ms, err := removal(ctx, d, s, h, name, false)
			if err != nil {
				return err
			}
			reps, err := sess.Plan(ctx, ms)
			if err != nil {
				return err
			}
			if changes(reps[0]) {
				mu.Lock()
				found = append(found, h)
				mu.Unlock()
			}
			return nil
		})
	})
	if err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("%s is on no host but %s: nothing to move; --old-host-gone restores it from backups", name, to)
	case 1:
		return found[0], nil
	default:
		slices.Sort(found)
		return "", fmt.Errorf("%s is on %s: hl remove it from all but one", name, strings.Join(found, ", "))
	}
}

// leave stops the service on the old host, backs it up, and removes it.
func leave(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, from, name string, withData, dryRun bool) error {
	return eachHost(ctx, []string{from}, func(h string, out io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			if withData {
				if dryRun {
					fmt.Fprintf(out, "%s on %s: would stop and back up\n", name, h)
				} else {
					r := wire.StoppedRun{Scope: name, Unit: backup.BackupUnit(name), KeepStopped: true}
					if err := sess.RunStopped(ctx, r); err != nil {
						return err
					}
					fmt.Fprintf(out, "%s on %s: stopped and backed up\n", name, h)
				}
			}
			ms, err := removal(ctx, d, s, h, name, false)
			if err != nil {
				return err
			}
			return planOrApply(ctx, cfg, sess, ms, out, dryRun)
		})
	})
}

// arrive applies the service on its new host and restores its data before
// starting its pod.
func arrive(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, b *bundle.Bundle, withData, dryRun bool) error {
	name := b.Scope
	return eachHost(ctx, []string{b.Host}, func(h string, out io.Writer) error {
		ms, err := d.Materialize(ctx, []*bundle.Bundle{b})
		if err != nil {
			return err
		}
		ms[0].Resolved.HoldMain = withData
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			if err := planOrApply(ctx, cfg, sess, ms, out, dryRun); err != nil || !withData {
				return err
			}
			if dryRun {
				fmt.Fprintf(out, "%s on %s: would restore latest and start\n", name, h)
				return nil
			}
			r := wire.StoppedRun{Scope: name, Unit: backup.RestoreUnit(name, "latest")}
			if err := sess.RunStopped(ctx, r); err != nil {
				return err
			}
			fmt.Fprintf(out, "%s on %s: restored latest and started\n", name, h)
			return nil
		})
	})
}

// planOrApply plans the bundles when dryRun, and applies them otherwise.
func planOrApply(ctx context.Context, cfg *config, sess *deploy.Session, ms []*deploy.Materialized, out io.Writer, dryRun bool) error {
	if dryRun {
		reps, err := sess.Plan(ctx, ms)
		printReports(out, ms, reps)
		return err
	}
	obs, err := sess.Observe(ctx, ms)
	if err != nil {
		return err
	}
	reps, err := sess.Apply(ctx, ms, obs)
	printReports(out, ms, reps)
	return errors.Join(err, savePublicKeys(cfg.Spec, out, reps))
}

// checkNotElsewhere fails if a service never applied on host is applied on
// another host: the spec moved it, and applying it here would run it twice,
// with the same MAC, its volumes empty here, and both hosts backing it up.
// Only the other hosts the spec gives services are asked, and only about
// services new to host, so most applies ask no other host.
func checkNotElsewhere(ctx context.Context, cfg *config, s *spec.Spec, sess *deploy.Session, ms []*deploy.Materialized) error {
	if len(ms) == 0 {
		return nil
	}
	host := ms[0].Resolved.Host
	var services []string
	for _, m := range ms {
		if m.Resolved.Scope != wire.ScopeHost {
			services = append(services, m.Resolved.Scope)
		}
	}
	if len(services) == 0 {
		return nil
	}
	statuses, err := sess.Status(ctx, services)
	if err != nil {
		return err
	}
	var fresh []string
	for i, st := range statuses {
		if st.Applied.IsZero() {
			fresh = append(fresh, services[i])
		}
	}
	if len(fresh) == 0 {
		return nil
	}

	others := otherServiceHosts(s, host)
	found := make([][]*wire.Status, len(others))
	errs := make([]error, len(others))
	d := deployer(cfg)
	var wg sync.WaitGroup
	for i, h := range others {
		wg.Go(func() {
			errs[i] = withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
				var err error
				found[i], err = sess.Status(ctx, fresh)
				return err
			})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return fmt.Errorf("checking whether %s already run on %s: %w", strings.Join(fresh, ", "), others[i], err)
		}
	}
	elsewhere := map[string][]*wire.Status{}
	for i, h := range others {
		elsewhere[h] = found[i]
	}
	return movedServices(elsewhere)
}

// otherServiceHosts returns the hosts but host that the spec gives services:
// a service moved away from one of them can still run there. A host given
// none, such as a VPS forwarding traffic, isn't asked, sparing its bastion; a
// host whose last service the spec moved away isn't either, which is why
// moves go through hl move.
func otherServiceHosts(s *spec.Spec, host string) []string {
	var others []string
	for _, h := range s.HostNames() {
		if h != host && len(s.Hosts[h].Services) > 0 {
			others = append(others, h)
		}
	}
	return others
}

// movedServices fails for each service another host has applied, given each
// host's status of the services.
func movedServices(elsewhere map[string][]*wire.Status) error {
	var errs []string
	for _, h := range slices.Sorted(maps.Keys(elsewhere)) {
		for _, st := range elsewhere[h] {
			if !st.Applied.IsZero() {
				errs = append(errs, fmt.Sprintf("%s is on %s: move it with hl move %s", st.Scope, h, st.Scope))
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "; "))
}
