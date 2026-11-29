package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
)

func statusCmd(cfg *config) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status [service...]",
		Short: "Show whether the units hl last applied to services are active",
		Long: `Show whether the units hl last applied to services are active, every
service by default. Each line lists the units that aren't active, including
failed units of a service's user manager that hl doesn't declare, such as the
containers quadlet generates. A host's own layer is shown by hl host status.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = serviceNames(s)
			}
			targets, err := serviceScopes(s, args)
			if err != nil {
				return err
			}
			return printStatus(ctx, cfg, s, targets, all)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "list every unit, not only those that aren't active")
	return cmd
}

func hostStatusCmd(cfg *config) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status [host...]",
		Short: "Show whether the units hl last applied to hosts are active",
		Long: `Show whether the units hl last applied to hosts are active: each host's
own layer and every service on it, every host by default. Each line lists the
units that aren't active, as hl status does.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = s.HostNames()
			}
			targets, err := hostScopes(s, args)
			if err != nil {
				return err
			}
			return printStatus(ctx, cfg, s, targets, all)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "list every unit, not only those that aren't active")
	return cmd
}

// printStatus prints the status of scopes, grouped by host.
func printStatus(ctx context.Context, cfg *config, s *spec.Spec, targets map[string][]string, all bool) error {
	d := deployer(cfg)
	return eachHost(ctx, slices.Sorted(maps.Keys(targets)), func(h string, out io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			statuses, err := sess.Status(ctx, targets[h])
			if err != nil {
				return err
			}
			for _, st := range statuses {
				deploy.PrintStatus(out, h, st, all, color())
			}
			return nil
		})
	})
}

// serviceScopes groups the services args name by the host each runs on.
func serviceScopes(s *spec.Spec, args []string) (map[string][]string, error) {
	targets := map[string][]string{}
	for _, a := range args {
		if _, ok := s.Hosts[a]; ok {
			return nil, fmt.Errorf("%q is a host: use hl host status", a)
		}
		if _, ok := s.Services[a]; !ok {
			return nil, fmt.Errorf("%q is not a service in the spec", a)
		}
		host, err := serviceHost(s, a)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(targets[host], a) {
			targets[host] = append(targets[host], a)
		}
	}
	return targets, nil
}

// hostScopes returns, for each host args name, its own layer and every
// service on it.
func hostScopes(s *spec.Spec, args []string) (map[string][]string, error) {
	targets := map[string][]string{}
	for _, a := range args {
		h, ok := s.Hosts[a]
		if !ok {
			return nil, fmt.Errorf("%q is not a host in the spec", a)
		}
		targets[a] = append([]string{bundle.ScopeHost}, h.Services...)
	}
	return targets, nil
}
