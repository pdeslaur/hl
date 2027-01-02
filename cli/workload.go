package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/compile"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
)

func workloadCmd(cfg *config, k modules.WorkloadKind) *cobra.Command {
	short := k.Short
	if short == "" {
		short = fmt.Sprintf("Manage %s workloads", k.Command)
	}
	cmd := &cobra.Command{
		Use:   k.Command,
		Short: short,
	}
	cmd.AddCommand(
		workloadPlanCmd(cfg, k),
		workloadApplyCmd(cfg, k),
		workloadStatusCmd(cfg, k),
		workloadRemoveCmd(cfg, k),
	)
	if k.Commands != nil {
		cmd.AddCommand(k.Commands()...)
	}
	return cmd
}

func workloadPlanCmd(cfg *config, k modules.WorkloadKind) *cobra.Command {
	return &cobra.Command{
		Use:   "plan [name...]",
		Short: fmt.Sprintf("Show what applying %s workloads would change, without changing anything", k.Command),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args, err = workloadNamesFor(s, k.Module)
				if err != nil {
					return err
				}
			}
			targets, err := resolveWorkloads(s, k, args)
			if err != nil {
				return err
			}
			if err := printWarnings(cmd.OutOrStdout(), s, args, compile.WorkloadWarnings); err != nil {
				return err
			}
			return forEachHost(ctx, cfg, s, targets, func(sess *deploy.Session, ms []*deploy.Materialized, out io.Writer) error {
				reps, err := sess.Plan(ctx, ms)
				printReports(out, ms, reps)
				return err
			})
		},
	}
}

func workloadApplyCmd(cfg *config, k modules.WorkloadKind) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "apply [name...]",
		Short: fmt.Sprintf("Apply %s workloads; never touches a host's own layer", k.Command),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if !yes && !stdinIsTerminal() {
				return errNoTerminal
			}
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args, err = workloadNamesFor(s, k.Module)
				if err != nil {
					return err
				}
			}
			targets, err := resolveWorkloads(s, k, args)
			if err != nil {
				return err
			}
			if err := printWarnings(cmd.OutOrStdout(), s, args, compile.WorkloadWarnings); err != nil {
				return err
			}
			d := deployer(cfg)
			hosts := slices.Sorted(maps.Keys(targets))
			byHost, err := materializeByHost(ctx, d, hosts, targets)
			if err != nil {
				return err
			}
			ss := newSessions(cfg, d, s)
			defer ss.close()
			plan := func(h string, out io.Writer) (bool, error) {
				sess, err := ss.get(ctx, h)
				if err != nil {
					return false, err
				}
				reps, err := sess.Plan(ctx, byHost[h])
				printReports(out, byHost[h], reps)
				return slices.ContainsFunc(reps, deploy.Changed), err
			}
			apply := func(h string, out io.Writer) error {
				sess, err := ss.get(ctx, h)
				if err != nil {
					return err
				}
				ms := byHost[h]
				obs, err := sess.Observe(ctx, ms)
				if err != nil {
					return err
				}
				reps, err := sess.Apply(ctx, ms, obs)
				printReports(out, ms, reps)
				return errors.Join(err, savePublicKeys(cfg.Spec, s, out, ms, reps))
			}
			return planAndApply(ctx, cmd.OutOrStdout(), hosts, yes, askApply, plan, apply)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "apply without planning first and asking")
	return cmd
}

func workloadStatusCmd(cfg *config, k modules.WorkloadKind) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status [name...]",
		Short: fmt.Sprintf("Show the status of %s workloads", k.Command),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args, err = workloadNamesFor(s, k.Module)
				if err != nil {
					return err
				}
			}
			targets, err := workloadScopes(s, k, args)
			if err != nil {
				return err
			}
			return printStatus(ctx, cfg, s, targets, all)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "list every unit, not only those that aren't active")
	return cmd
}

func workloadRemoveCmd(cfg *config, k modules.WorkloadKind) *cobra.Command {
	var dryRun, purge bool
	var from []string
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: fmt.Sprintf("Remove what hl installed for a %s workload, except where the spec places it", k.Command),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			name := args[0]
			hosts, err := candidateWorkloadHosts(s, k, name, from)
			if err != nil {
				return err
			}
			d := deployer(cfg)
			var mu sync.Mutex
			var found []string
			err = eachHost(ctx, hosts, func(h string, out io.Writer) error {
				return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
					ms, err := removal(ctx, d, s, h, name, purge)
					if err != nil {
						return err
					}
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
				if h := compile.WorkloadHostOf(s, name); h != "" {
					return fmt.Errorf("%s is only on %s, where the spec places it", name, h)
				}
				return fmt.Errorf("%s is on no host", name)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what removing would change, without changing anything")
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete any user created for the workload, with its home")
	cmd.Flags().StringSliceVar(&from, "from", nil, "the hosts to remove it from, sparing asking the others")
	return cmd
}

func workloadNames(s *spec.Spec) []string {
	return slices.Sorted(maps.Keys(s.Workloads))
}

func workloadNamesFor(s *spec.Spec, module string) ([]string, error) {
	var names []string
	for _, name := range workloadNames(s) {
		id, err := modules.ModuleID(s.Workloads[name])
		if err != nil {
			return nil, fmt.Errorf("workload %s: %w", name, err)
		}
		if id == module {
			names = append(names, name)
		}
	}
	return names, nil
}

func checkWorkloadKind(s *spec.Spec, k modules.WorkloadKind, name string) error {
	if _, ok := s.Hosts[name]; ok {
		return fmt.Errorf("%q is a host: use hl host", name)
	}
	if _, ok := s.Services[name]; ok {
		return fmt.Errorf("%q is a service, not a %s workload", name, k.Command)
	}
	raw, ok := s.Workloads[name]
	if !ok {
		return fmt.Errorf("%q is not a %s workload in the spec", name, k.Command)
	}
	id, err := modules.ModuleID(raw)
	if err != nil {
		return fmt.Errorf("workload %s: %w", name, err)
	}
	if id != k.Module {
		return fmt.Errorf("%q is a %s workload, not %s", name, id, k.Command)
	}
	return nil
}

func resolveWorkloads(s *spec.Spec, k modules.WorkloadKind, args []string) (map[string][]*bundle.Bundle, error) {
	targets := map[string][]*bundle.Bundle{}
	seen := map[string]bool{}
	for _, a := range args {
		if err := checkWorkloadKind(s, k, a); err != nil {
			return nil, err
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		b, err := compile.Workload(s, a)
		if err != nil {
			return nil, err
		}
		targets[b.Host] = append(targets[b.Host], b)
	}
	if err := checkHosts(s, slices.Sorted(maps.Keys(targets))); err != nil {
		return nil, err
	}
	return targets, nil
}

func workloadScopes(s *spec.Spec, k modules.WorkloadKind, args []string) (map[string][]string, error) {
	targets := map[string][]string{}
	for _, a := range args {
		if err := checkWorkloadKind(s, k, a); err != nil {
			return nil, err
		}
		host := compile.WorkloadHostOf(s, a)
		if host == "" {
			return nil, fmt.Errorf("workload %s is not placed on any host", a)
		}
		if !slices.Contains(targets[host], a) {
			targets[host] = append(targets[host], a)
		}
	}
	return targets, nil
}

func candidateWorkloadHosts(s *spec.Spec, k modules.WorkloadKind, name string, from []string) ([]string, error) {
	if _, ok := s.Hosts[name]; ok || name == wire.ScopeHost {
		return nil, fmt.Errorf("%q is a host, not a %s workload", name, k.Command)
	}
	if _, ok := s.Services[name]; ok {
		return nil, fmt.Errorf("%q is a service, not a %s workload", name, k.Command)
	}
	if raw, ok := s.Workloads[name]; ok {
		id, err := modules.ModuleID(raw)
		if err != nil {
			return nil, fmt.Errorf("workload %s: %w", name, err)
		}
		if id != k.Module {
			return nil, fmt.Errorf("%q is a %s workload, not %s", name, id, k.Command)
		}
	}
	keep := compile.WorkloadHostOf(s, name)
	var hosts []string
	for _, h := range s.HostNames() {
		if h != keep {
			hosts = append(hosts, h)
		}
	}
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
