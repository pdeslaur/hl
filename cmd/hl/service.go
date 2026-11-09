package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/home-infra/hl/internal/compile"
	"github.com/pdeslaur/home-infra/hl/internal/deploy"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
	"github.com/pdeslaur/home-infra/hl/internal/transport"
)

func serviceCmd(cfg *config) *cobra.Command {
	cmd := &cobra.Command{Use: "service", Short: "Operate one service"}
	cmd.AddCommand(serviceLogsCmd(cfg), serviceRestartCmd(cfg))
	return cmd
}

func serviceRestartCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "restart <service...>",
		Short: "Restart services' pods, as last applied",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec)
			if err != nil {
				return err
			}
			targets := map[string][]string{}
			for _, a := range args {
				host, err := serviceHost(s, a)
				if err != nil {
					return err
				}
				if !slices.Contains(targets[host], a) {
					targets[host] = append(targets[host], a)
				}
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

func serviceLogsCmd(cfg *config) *cobra.Command {
	var opts logsOptions
	cmd := &cobra.Command{
		Use:   "logs <service>",
		Short: "Show a service's journal: its units and containers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec)
			if err != nil {
				return err
			}
			host, err := serviceHost(s, args[0])
			if err != nil {
				return err
			}
			h := s.Hosts[host]
			conn, err := transport.Dial(ctx, h.SSH.Host, h.SSH.User, cfg.SSHAuthSock)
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
	return cmd
}

type logsOptions struct {
	follow bool
	lines  int
	since  string
}

// logsCommand returns the shell command printing a service's journal. Every
// process of the service runs as its user, containers included, so its uid
// selects them all.
func logsCommand(service string, sudo bool, o logsOptions) string {
	args := []string{"journalctl", "--no-pager", "-n", strconv.Itoa(o.lines)}
	if o.follow {
		args = append(args, "-f")
	}
	if o.since != "" {
		args = append(args, "--since", transport.Quote(o.since))
	}
	args = append(args, `_UID="$(id -u `+transport.Quote(service)+`)"`)
	cmd := strings.Join(args, " ")
	if sudo {
		cmd = "sudo -n " + cmd
	}
	return cmd
}
