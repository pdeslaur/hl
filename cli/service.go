package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/compile"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/internal/wire"
)

func removeCmd(cfg *config) *cobra.Command {
	var dryRun, purge bool
	var from []string
	cmd := &cobra.Command{
		Use:   "remove <service>",
		Short: "Stop a service and remove what hl installed for it, except where the spec places it",
		Long: `Stop a service and remove what hl installed for it, on every host but
the one the spec places it on: the next hl apply would bring it back
there. This removes a service that left the spec, or that moved to another
host.

The service's units are stopped and disabled, and its files deleted. Its
user, home and volumes stay unless --purge, which deletes the user hl
created for the service, with its home: its podman volumes and images go
too. Backups and NAS-backed paths stay.

hl asks each host that can run services whether it has the service, unless
--from names the hosts to remove it from.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			name := args[0]
			hosts, err := candidateHosts(s, name, from)
			if err != nil {
				return err
			}
			return removeScope(ctx, cfg, s, name, hosts, compile.HostOf(s, name), dryRun, purge)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what removing would change, without changing anything")
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete the service's user, home and volumes")
	cmd.Flags().StringSliceVar(&from, "from", nil, "the hosts to remove it from, sparing asking the others")
	return cmd
}

// removeScope removes a service or workload from each of the hosts that has
// it, or with dryRun shows what that would change. It fails if none has it,
// naming placed, the host the spec places it on, if any.
func removeScope(ctx context.Context, cfg *config, s *spec.Spec, name string, hosts []string, placed string, dryRun, purge bool) error {
	d := deployer(cfg)
	var mu sync.Mutex
	var found []string
	err := eachHost(ctx, hosts, func(h string, out io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			ms, err := removal(ctx, d, s, h, name, purge)
			if err != nil {
				return err
			}
			// Planning first finds the hosts with something to remove,
			// and leaves the others' manifests untouched.
			reps, err := sess.Plan(ctx, ms)
			if err != nil {
				printReports(out, ms, reps)
				return err
			}
			if !deploy.Changed(reps[0]) {
				return nil
			}
			mu.Lock()
			found = append(found, h)
			mu.Unlock()

			if !dryRun {
				var obs *wire.Observed
				if obs, err = sess.Observe(ctx, ms); err != nil {
					return err
				}
				reps, err = sess.Apply(ctx, ms, obs)
			}
			printReports(out, ms, reps)
			return err
		})
	})
	if err != nil {
		return err
	}
	if len(found) == 0 {
		if placed != "" {
			return fmt.Errorf("%s is only on %s, where the spec places it", name, placed)
		}
		return fmt.Errorf("%s is on no host", name)
	}
	return nil
}

// removal returns the bundle removing a service from a host: one that
// declares nothing removes its scope. With purge, it removes the service's
// user, named after it, too.
func removal(ctx context.Context, d *deploy.Deployer, s *spec.Spec, host, name string, purge bool) ([]*deploy.Materialized, error) {
	empty := &bundle.Bundle{Host: host, Scope: name, Platform: s.Hosts[host].Platform}
	ms, err := d.Materialize(ctx, []*bundle.Bundle{empty})
	if err != nil {
		return nil, err
	}
	if purge {
		ms[0].Resolved.RemoveUsers = []string{name}
	}
	return ms, nil
}

// fileChanges reports whether applying would change a file or package,
// leaving aside what it would do to units.
func fileChanges(rep *wire.Report) bool {
	return len(rep.Changes) > 0
}

// removalHosts returns the hosts to remove a service from: every host but
// the one the spec places it on. The service may have left the spec.
func removalHosts(s *spec.Spec, name string) ([]string, error) {
	if _, ok := s.Hosts[name]; ok || name == wire.ScopeHost {
		return nil, fmt.Errorf("%q is a host, not a service", name)
	}
	return hostsExcept(s, compile.HostOf(s, name)), nil
}

// hostsExcept returns every host but keep, which may be "".
func hostsExcept(s *spec.Spec, keep string) []string {
	var hosts []string
	for _, h := range s.HostNames() {
		if h != keep {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// candidateHosts returns the hosts asked whether they run the service, to
// move or remove it: from alone when given, else removalHosts' that can run
// it.
func candidateHosts(s *spec.Spec, name string, from []string) ([]string, error) {
	hosts, err := removalHosts(s, name)
	if err != nil {
		return nil, err
	}
	return filterCandidateHosts(s, name, hosts, from)
}

// filterCandidateHosts returns the hosts asked whether they have a service or
// workload, of hosts, those the spec doesn't place it on: from alone when
// given, else those whose platform runs systemd, which services and workloads
// need: a JetKVM never runs one. A host the spec gives none is asked too: this
// one may have been its last.
func filterCandidateHosts(s *spec.Spec, name string, hosts, from []string) ([]string, error) {
	if len(from) > 0 {
		for _, h := range from {
			if _, ok := s.Hosts[h]; !ok {
				return nil, fmt.Errorf("--from: no host %q (hosts: %v)", h, s.HostNames())
			}
			if !slices.Contains(hosts, h) {
				return nil, fmt.Errorf("--from %s is the host the spec places %s on", h, name)
			}
		}
		return from, nil
	}
	var candidates []string
	for _, h := range hosts {
		if s.Hosts[h].Platform.Init == bundle.Systemd {
			candidates = append(candidates, h)
		}
	}
	return candidates, nil
}

func backupCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "backup <service...>",
		Short: "Back up services' volumes now, with their pods stopped",
		Long: `Back up services' volumes now, as their timers do every 6 hours, but
with their pods stopped, so the snapshot is consistent, as before a move.
Each pod starts again once its backup succeeds; if a backup fails, its pod
stays stopped, and hl restart starts it again. The result is
reported as the scheduled backups' are.`,
		Example: `  hl backup homebox`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			targets, err := serviceTargets(s, args)
			if err != nil {
				return err
			}
			for _, name := range args {
				b, err := compile.Service(s, name)
				if err != nil {
					return err
				}
				if !compile.HasBackupData(b) {
					return fmt.Errorf("%s has no volumes that backups hold", name)
				}
			}
			d := deployer(cfg)
			return eachHost(ctx, slices.Sorted(maps.Keys(targets)), func(h string, out io.Writer) error {
				return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
					for _, name := range targets[h] {
						r := wire.StoppedRun{Scope: name, Unit: compile.BackupUnit(name)}
						if err := sess.RunStopped(ctx, r); err != nil {
							return err
						}
						fmt.Fprintf(out, "%s on %s: backed up\n", name, h)
					}
					return nil
				})
			})
		},
	}
}

func restoreCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <service> [snapshot]",
		Short: "Restore a service's volumes from a backup snapshot, the latest by default",
		Long: `Restore a service's volumes from a backup snapshot: "latest", the
default, or a snapshot ID. The latest is the service's, whichever host
took it.

The service is applied first, so that its restore unit and volumes match
the spec. Then its pod is stopped, each volume backups hold is replaced by
the snapshot's copy, files the snapshot doesn't hold included, and the pod
starts again. If the restore fails, the pod stays stopped. Volumes listed
in backup.exclude, ~/.config and secrets are left as they are: hl writes
the last two on every apply.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			name, snapshot := args[0], "latest"
			if len(args) == 2 {
				snapshot = args[1]
			}
			if !snapshotRE.MatchString(snapshot) {
				return fmt.Errorf("snapshot %q is neither latest nor a snapshot ID", snapshot)
			}
			host, err := serviceHost(s, name)
			if err != nil {
				return err
			}
			b, err := compile.Service(s, name)
			if err != nil {
				return err
			}
			if err := compile.CheckHost(s, host); err != nil {
				return err
			}
			if !compile.HasBackupData(b) {
				return fmt.Errorf("%s has no volumes that backups hold", name)
			}
			d := deployer(cfg)
			return eachHost(ctx, []string{host}, func(h string, out io.Writer) error {
				ms, err := d.Materialize(ctx, []*bundle.Bundle{b})
				if err != nil {
					return err
				}
				return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
					if err := checkNotElsewhere(ctx, cfg, s, sess, ms); err != nil {
						return err
					}
					if err := planOrApply(ctx, cfg, s, sess, ms, out, false); err != nil {
						return err
					}
					r := wire.StoppedRun{Scope: name, Unit: compile.RestoreUnit(name, snapshot)}
					if err := sess.RunStopped(ctx, r); err != nil {
						return err
					}
					fmt.Fprintf(out, "%s on %s: restored %s\n", name, h, snapshot)
					return nil
				})
			})
		},
	}
}

// snapshotRE matches the snapshots hl restore takes, which a unit
// instance name can hold.
var snapshotRE = regexp.MustCompile(`^(latest|[0-9a-f]{8,64})$`)

func restartCmd(cfg *config) *cobra.Command {
	var containers []string
	cmd := &cobra.Command{
		Use:   "restart <service...> [-c container]...",
		Short: "Restart services' pods, as last applied, or some of their containers",
		Example: `  hl restart media
  hl restart media exitnode -c mtls-site`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			targets, err := serviceTargets(s, args)
			if err != nil {
				return err
			}
			if len(containers) > 0 {
				return eachHost(ctx, slices.Sorted(maps.Keys(targets)), func(h string, out io.Writer) error {
					return restartContainers(ctx, cfg, s.Hosts[h], h, targets[h], containers, out)
				})
			}
			d := deployer(cfg)
			return eachHost(ctx, slices.Sorted(maps.Keys(targets)), func(h string, out io.Writer) error {
				return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
					if err := sess.Restart(ctx, targets[h]); err != nil {
						return err
					}
					for _, svc := range targets[h] {
						fmt.Fprintf(out, "%s on %s: restarted\n", svc, h)
					}
					return nil
				})
			})
		},
	}
	cmd.Flags().StringArrayVarP(&containers, "container", "c", nil, `restart only this container of each service, as the service names it, e.g. "mtls-site"; repeatable`)
	return cmd
}

func stopCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:     "stop <service...>",
		Short:   "Stop services' pods until hl restart, an apply restarting them, or a reboot",
		Example: `  hl stop homebox`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			targets, err := serviceTargets(s, args)
			if err != nil {
				return err
			}
			d := deployer(cfg)
			return eachHost(ctx, slices.Sorted(maps.Keys(targets)), func(h string, out io.Writer) error {
				return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
					if err := sess.Stop(ctx, targets[h]); err != nil {
						return err
					}
					for _, svc := range targets[h] {
						fmt.Fprintf(out, "%s on %s: stopped\n", svc, h)
					}
					return nil
				})
			})
		},
	}
}

// restartContainers restarts the containers of each service on a host over SSH:
// a container's unit belongs to its service's user manager and has its name.
// Unlike a pod restart, it needs no agent, as a failed sidecar doesn't.
func restartContainers(ctx context.Context, cfg *config, h spec.Host, host string, services, containers []string, out io.Writer) error {
	conn, err := dialHost(ctx, cfg, h, host)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, svc := range services {
		if err := conn.Run(ctx, restartCommand(svc, containers, h.Platform.Sudo), nil, out, out); err != nil {
			return fmt.Errorf("%s: %w", svc, err)
		}
		fmt.Fprintf(out, "%s on %s: restarted %s\n", svc, host, strings.Join(containers, ", "))
	}
	return nil
}

// restartCommand returns the shell command restarting containers of the
// service, which also starts them if they failed.
func restartCommand(service string, containers []string, sudo bool) string {
	cmd := []string{"systemctl", "--user", "-M", transport.Quote(service + "@"), "restart"}
	for _, c := range containers {
		cmd = append(cmd, transport.Quote(service+"-"+c+".service"))
	}
	s := strings.Join(cmd, " ")
	if sudo {
		s = "sudo -n " + s
	}
	return s
}

// serviceTargets groups the services by the host that runs them, once each.
func serviceTargets(s *spec.Spec, names []string) (map[string][]string, error) {
	targets := map[string][]string{}
	for _, name := range names {
		host, err := serviceHost(s, name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(targets[host], name) {
			targets[host] = append(targets[host], name)
		}
	}
	return targets, nil
}

// serviceHost returns the host that runs the service.
func serviceHost(s *spec.Spec, name string) (string, error) {
	if _, ok := s.Services[name]; !ok {
		return "", fmt.Errorf("%q is not a service in the spec", name)
	}
	host := compile.HostOf(s, name)
	if host == "" {
		return "", fmt.Errorf("service %s is not enabled on any host", name)
	}
	return host, nil
}

func logsCmd(cfg *config) *cobra.Command {
	var opts logsOptions
	cmd := &cobra.Command{
		Use:   "logs <service> [-c container]",
		Short: "Show a service's journal: its units and containers, or one container's",
		Example: `  hl logs media -f
  hl logs spire-server -c keybroker -n 20`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			host, err := serviceHost(s, args[0])
			if err != nil {
				return err
			}
			h := s.Hosts[host]
			conn, err := dialHost(ctx, cfg, h, host)
			if err != nil {
				return err
			}
			defer conn.Close()
			err = conn.Run(ctx, logsCommand(args[0], h.Platform.Sudo, opts), nil, cmd.OutOrStdout(), cmd.ErrOrStderr())
			if ctx.Err() != nil {
				return nil // interrupted while following
			}
			return err
		},
	}
	cmd.Flags().BoolVarP(&opts.follow, "follow", "f", false, "keep printing new entries")
	cmd.Flags().IntVarP(&opts.lines, "lines", "n", 100, "number of recent entries to show")
	cmd.Flags().StringVar(&opts.since, "since", "", `show entries since a time, e.g. "-1h" or "2026-11-09 10:00"`)
	cmd.Flags().StringVarP(&opts.container, "container", "c", "", `only this container, as the service names it, e.g. "app" or "mtls-site"`)
	return cmd
}

type logsOptions struct {
	follow    bool
	lines     int
	since     string
	container string
}

// logsCommand returns the shell command printing a service's journal. Every
// process of the service runs as its user, containers included, so its uid
// selects them all. A container's are those of its unit: what its processes
// log, conmon's included, and the user manager's messages about the unit.
func logsCommand(service string, sudo bool, o logsOptions) string {
	args := []string{"journalctl", "--no-pager", "-n", strconv.Itoa(o.lines)}
	if o.follow {
		args = append(args, "-f")
	}
	if o.since != "" {
		args = append(args, "--since", transport.Quote(o.since))
	}
	uid := `_UID="$(id -u ` + transport.Quote(service) + `)"`
	if o.container == "" {
		args = append(args, uid)
	} else {
		unit := transport.Quote(service + "-" + o.container + ".service")
		args = append(args, uid, "_SYSTEMD_USER_UNIT="+unit, "+", uid, "USER_UNIT="+unit)
	}
	cmd := strings.Join(args, " ")
	if sudo {
		cmd = "sudo -n " + cmd
	}
	return cmd
}

func execCmd(cfg *config) *cobra.Command {
	var container string
	cmd := &cobra.Command{
		Use:   "exec <service> [-c container] -- <command...>",
		Short: "Run a command in one of a service's containers",
		Example: `  hl exec media -- curl -sS http://site:8080/healthz
  hl exec media -c mtls-site -- ls /`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			host, err := serviceHost(s, args[0])
			if err != nil {
				return err
			}
			h := s.Hosts[host]
			conn, err := dialHost(ctx, cfg, h, host)
			if err != nil {
				return err
			}
			defer conn.Close()
			return conn.Run(ctx, execCommand(args[0], container, h.Platform.Sudo, args[1:]), nil, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVarP(&container, "container", "c", "app", `the container, as the service names it, e.g. "proxy" or "mtls-site"`)
	return cmd
}

// execCommand returns the shell command running args in a container of the
// service. The containers belong to the service's user manager, which
// systemd-run reaches as root, without a login session. --collect unloads its
// transient unit even when the command fails, so failures don't linger in
// hl status.
func execCommand(service, container string, sudo bool, args []string) string {
	cmd := []string{"systemd-run", "--user", "-M", transport.Quote(service + "@"), "--wait", "--pipe", "--quiet", "--collect",
		"/usr/bin/podman", "exec", transport.Quote(service + "-" + container)}
	for _, a := range args {
		cmd = append(cmd, transport.Quote(a))
	}
	s := strings.Join(cmd, " ")
	if sudo {
		s = "sudo -n " + s
	}
	return s
}
