package cli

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
)

func moveCmd(cfg *config) *cobra.Command {
	var dryRun, oldHostGone, discardData bool
	var from string
	cmd := &cobra.Command{
		Use:   "move <service>",
		Short: "Move a service, with its data, to the host the spec places it on",
		Long: `Move a service, with its data, to the host the spec places it on,
from the one it runs on. Change its host in the spec first.

hl finds the old host by asking each host that can run services, unless
--from names it. Its session there carries the whole move, as does the new
host's, so each host asks for a security key once.

Before the old host lets go of it, the new host must be ready: its host
layer applied, since a host gets what a service needs of it, its VLAN
among them, only once the spec places the service there, and the
service's packages installed, offering to reboot into them on MicroOS.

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
--discard-data moves it without them, leaving them on the old host.

Once moved, hl names what else to apply: the SPIRE server, whose entries
for a service with a SPIFFE ID name its host's agent, and the hosts holding
a public key the new host replaced, such as a forwarder's WireGuard peer.`,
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
			if err := compile.CheckHost(s, to); err != nil {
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
			withData := compile.HasBackupData(b)
			d := deployer(cfg)
			var old *oldHost
			if !oldHostGone {
				var fromHosts []string
				if from != "" {
					fromHosts = []string{from}
				}
				hosts, err := candidateHosts(s, name, fromHosts)
				if err != nil {
					return err
				}
				if old, err = runningHost(ctx, cfg, d, s, name, to, hosts); err != nil {
					return err
				}
				defer old.close()
			}
			if err := prepareHost(ctx, cfg, d, s, b, dryRun); err != nil {
				return err
			}
			if old != nil {
				if err := leave(ctx, cfg, d, s, old, name, withData, dryRun); err != nil {
					return err
				}
			}
			if err := arrive(ctx, cfg, d, s, b, withData, dryRun); err != nil {
				return err
			}
			if !dryRun {
				followUps, err := moveFollowUps(s, name)
				if err != nil {
					return err
				}
				for _, f := range followUps {
					fmt.Println(f)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what moving would change, without changing anything")
	cmd.Flags().BoolVar(&oldHostGone, "old-host-gone", false, "skip the old host and restore the latest snapshot")
	cmd.Flags().BoolVar(&discardData, "discard-data", false, "move a service whose volumes no backup holds, leaving them behind")
	cmd.Flags().StringVar(&from, "from", "", "the host the service runs on, sparing asking the others")
	cmd.MarkFlagsMutuallyExclusive("from", "old-host-gone")
	return cmd
}

// oldHost is the host a service runs on before it moves, with the session
// that found it there, which the move goes on with.
type oldHost struct {
	name  string
	sess  *deploy.Session
	close func()
}

// runningHost returns the one host of hosts the service is on, keeping its
// session open and closing the others'.
func runningHost(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, name, to string, hosts []string) (*oldHost, error) {
	var mu sync.Mutex
	var found []*oldHost
	err := eachHost(ctx, hosts, func(h string, _ io.Writer) error {
		sess, closeSess, err := openSession(ctx, cfg, d, s, h)
		if err != nil {
			return err
		}
		on, err := runsService(ctx, d, s, sess, h, name)
		if err != nil || !on {
			closeSess()
			return err
		}
		mu.Lock()
		found = append(found, &oldHost{name: h, sess: sess, close: closeSess})
		mu.Unlock()
		return nil
	})
	if err == nil && len(found) == 1 {
		return found[0], nil
	}
	var names []string
	for _, o := range found {
		o.close()
		names = append(names, o.name)
	}
	switch {
	case err != nil:
		return nil, err
	case len(found) == 0:
		return nil, fmt.Errorf("%s is on no host but %s: nothing to move; --old-host-gone restores it from backups", name, to)
	default:
		slices.Sort(names)
		return nil, fmt.Errorf("%s is on %s: hl remove it from all but one", name, strings.Join(names, ", "))
	}
}

// runsService reports whether removing the service from host h would change
// anything there: whether it runs there.
func runsService(ctx context.Context, d *deploy.Deployer, s *spec.Spec, sess *deploy.Session, h, name string) (bool, error) {
	ms, err := removal(ctx, d, s, h, name, false)
	if err != nil {
		return false, err
	}
	reps, err := sess.Plan(ctx, ms)
	if err != nil {
		return false, err
	}
	return deploy.Changed(reps[0]), nil
}

// prepareHost readies the service's new host before the old one lets go of
// it, so a move that can't finish fails while the service still runs. The
// host's layer must have no file or package to change: a host gets what
// its services need of it, VLANs among them, only once the spec places them
// there. Its units' states don't count: one failed waiting for a service
// being moved, such as the SPIRE server, may only start once it arrives. Then, unless
// dryRun, the service's packages are installed; on MicroOS they go into a
// snapshot the host must reboot into, which, as hl host apply does, it
// offers, installing again until none is missing.
func prepareHost(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, b *bundle.Bundle, dryRun bool) error {
	hb, err := compile.Host(s, b.Host)
	if err != nil {
		return err
	}
	layer, err := d.Materialize(ctx, []*bundle.Bundle{hb})
	if err != nil {
		return err
	}
	packages := []*deploy.Materialized{deploy.PackagesOnly(b)}
	reboot := false
	err = eachHost(ctx, []string{b.Host}, func(h string, out io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			reps, err := sess.Plan(ctx, layer)
			if err != nil {
				return err
			}
			if fileChanges(reps[0]) {
				printReports(out, layer, reps)
				return fmt.Errorf("%s's host layer has changes %s may need: hl host apply %s first", h, b.Scope, h)
			}
			if dryRun || len(b.Packages) == 0 {
				return nil
			}
			if reps, err = sess.Plan(ctx, packages); err != nil || !deploy.Changed(reps[0]) {
				return err
			}
			err = planOrApply(ctx, cfg, s, sess, packages, out, false)
			if errors.Is(err, deploy.ErrReboot) {
				reboot = true
				return nil
			}
			return err
		})
	})
	if err != nil || !reboot {
		return err
	}
	// After eachHost, which prints the host's output, so the question
	// follows what it asks about.
	return rebootAndReapply(ctx, cfg, d, s, b.Host, packages)
}

// leave stops the service on the old host, backs it up, and removes it.
func leave(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, old *oldHost, name string, withData, dryRun bool) error {
	return eachHost(ctx, []string{old.name}, func(h string, out io.Writer) error {
		sess := old.sess
		if withData {
			if dryRun {
				fmt.Fprintf(out, "%s on %s: would stop and back up\n", name, h)
			} else {
				r := wire.StoppedRun{Scope: name, Unit: compile.BackupUnit(name), KeepStopped: true}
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
		return planOrApply(ctx, cfg, s, sess, ms, out, dryRun)
	})
}

// moveFollowUps returns what else a moved service needs applied: the SPIRE
// server, whose entries for a service with a SPIFFE ID name its host's
// agent, so the new host's agent has none for it until then.
func moveFollowUps(s *spec.Spec, name string) ([]string, error) {
	server := s.IdentityServer()
	if server == "" || server == name {
		return nil, nil
	}
	spiffe, err := compile.UsesSPIFFE(s, name)
	if err != nil {
		return nil, err
	}
	if !spiffe {
		return nil, nil
	}
	return []string{fmt.Sprintf("%s's SPIFFE entries name its old host's agent until the server's are applied: hl apply %s", name, server)}, nil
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
			if err := planOrApply(ctx, cfg, s, sess, ms, out, dryRun); err != nil || !withData {
				return err
			}
			if dryRun {
				fmt.Fprintf(out, "%s on %s: would restore latest and start\n", name, h)
				return nil
			}
			r := wire.StoppedRun{Scope: name, Unit: compile.RestoreUnit(name, "latest")}
			if err := sess.RunStopped(ctx, r); err != nil {
				return err
			}
			fmt.Fprintf(out, "%s on %s: restored latest and started\n", name, h)
			return nil
		})
	})
}

// planOrApply plans the bundles when dryRun, and applies them otherwise.
func planOrApply(ctx context.Context, cfg *config, s *spec.Spec, sess *deploy.Session, ms []*deploy.Materialized, out io.Writer, dryRun bool) error {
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
	return errors.Join(err, savePublicKeys(cfg.Spec, s, out, ms, reps))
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
