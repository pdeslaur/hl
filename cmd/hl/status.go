package main

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/internal/deploy"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
)

func statusCmd(cfg *config) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status [host|service...]",
		Short: "Show whether the units hl last applied are active",
		Long: `Show whether the units hl last applied are active.

A host shows its own layer and every service on it; a service shows only
itself. Without arguments, every host is shown. Each line lists the units
that aren't active, including failed units of a service's user manager that
hl doesn't declare, such as the containers quadlet generates.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = s.HostNames()
			}
			targets, err := scopes(s, args)
			if err != nil {
				return err
			}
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
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "list every unit, not only those that aren't active")
	return cmd
}

// scopes returns the scopes args name, grouped by host. A host stands for its
// layer and every service on it.
func scopes(s *spec.Spec, args []string) (map[string][]string, error) {
	targets := map[string][]string{}
	add := func(host, scope string) {
		if !slices.Contains(targets[host], scope) {
			targets[host] = append(targets[host], scope)
		}
	}
	for _, a := range args {
		if h, ok := s.Hosts[a]; ok {
			add(a, bundle.ScopeHost)
			for _, svc := range h.Services {
				add(a, svc)
			}
			continue
		}
		if _, ok := s.Services[a]; !ok {
			return nil, fmt.Errorf("%q is neither a host nor a service in the spec", a)
		}
		host, err := serviceHost(s, a)
		if err != nil {
			return nil, err
		}
		add(host, a)
	}
	return targets, nil
}
