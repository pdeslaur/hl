package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/chainguard-dev/clog"
	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bastions"
	// The bastion providers hl ships, which register themselves.
	_ "github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agentbin"
	"github.com/pdeslaur/hl/internal/compile"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/secrets"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/internal/wire"
)

func checkCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Load and validate the spec and compile every host and service, without network access",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := spec.Load(cmd.Context(), cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, name := range s.HostNames() {
				if _, err := bastions.Decode(s.Hosts[name].SSH.Bastion); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				b, err := compile.Host(s, name)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "%s: %d files, %d units\n", name, len(b.Files), len(b.Units))
			}
			for _, name := range serviceNames(s) {
				b, err := compile.Service(s, name)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "%s on %s: %d files, %d units\n", name, b.Host, len(b.Files), len(b.Units))
			}
			warnings, err := compile.Warnings(s, serviceNames(s))
			if err != nil {
				return err
			}
			for _, w := range warnings {
				fmt.Fprintf(out, "warning: %s\n", w)
			}
			return nil
		},
	}
}

func planCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "plan [service...]",
		Short: "Show what applying services would change, without changing anything",
		Long: `Show what applying services would change, without changing anything,
every service by default. A host's own layer is planned with hl host plan.
The agent is installed or upgraded first, since it isn't managed state.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = serviceNames(s)
			}
			for _, a := range args {
				if _, ok := s.Hosts[a]; ok {
					return fmt.Errorf("%q is a host: use hl host plan", a)
				}
			}
			targets, err := resolve(s, args)
			if err != nil {
				return err
			}
			warnings, err := compile.Warnings(s, args)
			if err != nil {
				return err
			}
			for _, w := range warnings {
				fmt.Fprintf(cmd.OutOrStdout(), "warning: %s\n", w)
			}
			return forEachHost(ctx, cfg, s, targets, func(sess *deploy.Session, ms []*deploy.Materialized, out io.Writer) error {
				if err := checkNotElsewhere(ctx, cfg, s, sess, ms); err != nil {
					fmt.Fprintf(out, "warning: %v\n", err)
				}
				reps, err := sess.Plan(ctx, ms)
				printReports(out, ms, reps)
				return err
			})
		},
	}
}

func applyCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "apply [service...]",
		Short: "Apply services; never touches a host's own layer",
		Long: `Apply services, every one of them by default. A host's own layer
(hl host apply) is never applied here, so a service deploy can't change a
host's networking.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = serviceNames(s)
			}
			for _, a := range args {
				if _, ok := s.Services[a]; !ok {
					return fmt.Errorf("%q is not a service in the spec", a)
				}
			}
			targets, err := resolve(s, args)
			if err != nil {
				return err
			}
			return forEachHost(ctx, cfg, s, targets, func(sess *deploy.Session, ms []*deploy.Materialized, out io.Writer) error {
				if err := checkNotElsewhere(ctx, cfg, s, sess, ms); err != nil {
					return err
				}
				obs, err := sess.Observe(ctx, ms)
				if err != nil {
					return err
				}
				reps, err := sess.Apply(ctx, ms, obs)
				printReports(out, ms, reps)
				return errors.Join(err, savePublicKeys(cfg.Spec, s, out, ms, reps))
			})
		},
	}
}

func hostAddCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "add <host>",
		Short: "First apply of the layer of a host hl has never managed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			return applyHosts(ctx, cfg, s, args, true)
		},
	}
}

func hostApplyCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "apply <host...>",
		Short: "Apply hosts' own layers",
		Long: `Apply hosts' own layers, one host at a time in the order given,
stopping at the first that fails. Their services are applied with hl apply.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			return applyHosts(ctx, cfg, s, args, false)
		},
	}
}

func hostPlanCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "plan [host...]",
		Short: "Show what applying a host's own layer would change, without changing anything",
		Long: `Show what applying hosts' own layers would change, without changing
anything, every host by default. Their services are planned with hl plan.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = s.HostNames()
			}
			targets, err := hostTargets(s, args)
			if err != nil {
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

// hostTargets compiles the layer of each named host.
func hostTargets(s *spec.Spec, names []string) (map[string][]*bundle.Bundle, error) {
	targets := map[string][]*bundle.Bundle{}
	for _, a := range names {
		if _, ok := s.Hosts[a]; !ok {
			return nil, fmt.Errorf("%q is not a host in the spec", a)
		}
		b, err := compile.Host(s, a)
		if err != nil {
			return nil, err
		}
		targets[a] = []*bundle.Bundle{b}
	}
	return targets, nil
}

// applyHosts applies the hosts' layers one at a time in the order given,
// stopping at the first that fails. Their secrets are resolved first, with
// one call.
func applyHosts(ctx context.Context, cfg *config, s *spec.Spec, names []string, add bool) error {
	targets, err := hostTargets(s, names)
	if err != nil {
		return err
	}
	d := deployer(cfg)
	byHost, err := materializeByHost(ctx, d, names, targets)
	if err != nil {
		return err
	}
	for i, a := range names {
		if err := applyHost(ctx, cfg, d, s, a, byHost[a], add); err != nil {
			if rest := names[i+1:]; len(rest) > 0 {
				return fmt.Errorf("%w; not applied: %s", err, strings.Join(rest, " "))
			}
			return err
		}
	}
	return nil
}

// applyHost applies a host's layer. When the host needs a reboot to finish
// installing packages, it offers to reboot it, then applies again.
func applyHost(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, name string, ms []*deploy.Materialized, add bool) error {
	h := s.Hosts[name]
	for {
		err := withSession(ctx, cfg, d, s, name, func(sess *deploy.Session) error {
			return applyHostLayer(ctx, cfg, s, sess, ms, name, add)
		})
		if !errors.Is(err, deploy.ErrReboot) {
			return err
		}
		if !confirm(fmt.Sprintf("%s needs a reboot to finish installing packages. Reboot it now?", name)) {
			again := "hl host apply"
			if add {
				again = "hl host add"
			}
			return fmt.Errorf("%w: reboot %s, then %s %s", err, name, again, name)
		}
		if err := rebootHost(ctx, cfg, h, name); err != nil {
			return err
		}
	}
}

// applyHostLayer applies the host's layer, once add or apply agrees with
// whether it was applied before.
func applyHostLayer(ctx context.Context, cfg *config, s *spec.Spec, sess *deploy.Session, ms []*deploy.Materialized, name string, add bool) error {
	obs, err := sess.Observe(ctx, ms)
	if err != nil {
		return err
	}
	var applied bool
	if obs.Manifest != nil {
		_, applied = obs.Manifest.Scopes[wire.ScopeHost]
	}
	switch {
	case add && applied:
		return fmt.Errorf("%s's layer was already applied: use hl host apply", name)
	case !add && !applied:
		return fmt.Errorf("%s's layer has never been applied: use hl host add", name)
	}
	reps, err := sess.Apply(ctx, ms, obs)
	printReports(os.Stdout, ms, reps)
	return errors.Join(err, savePublicKeys(cfg.Spec, s, os.Stdout, ms, reps))
}

// resolve compiles the services named by args, grouped by host.
func resolve(s *spec.Spec, args []string) (map[string][]*bundle.Bundle, error) {
	targets := map[string][]*bundle.Bundle{}
	seen := map[string]bool{}
	for _, a := range args {
		if s.Services[a] == nil {
			return nil, fmt.Errorf("%q is not a service in the spec", a)
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		b, err := compile.Service(s, a)
		if err != nil {
			return nil, err
		}
		targets[b.Host] = append(targets[b.Host], b)
	}
	return targets, nil
}

// forEachHost resolves every host's secrets with one call, then connects to
// each host concurrently, installs the agent, and calls f once with all of
// its bundles, so a host costs the same number of exchanges however many
// services it runs. Output is printed host by host.
func forEachHost(ctx context.Context, cfg *config, s *spec.Spec, targets map[string][]*bundle.Bundle,
	f func(*deploy.Session, []*deploy.Materialized, io.Writer) error) error {
	d := deployer(cfg)
	hosts := slices.Sorted(maps.Keys(targets))
	byHost, err := materializeByHost(ctx, d, hosts, targets)
	if err != nil {
		return err
	}
	return eachHost(ctx, hosts, func(h string, out io.Writer) error {
		return withSession(ctx, cfg, d, s, h, func(sess *deploy.Session) error {
			return f(sess, byHost[h], out)
		})
	})
}

// materializeByHost materializes the hosts' bundles together, so that their
// secrets are resolved with one call to each provider and 1Password asks
// for approval once, and returns them by host.
func materializeByHost(ctx context.Context, d *deploy.Deployer, hosts []string, targets map[string][]*bundle.Bundle) (map[string][]*deploy.Materialized, error) {
	var all []*bundle.Bundle
	for _, h := range hosts {
		all = append(all, targets[h]...)
	}
	ms, err := d.Materialize(ctx, all)
	if err != nil {
		return nil, err
	}
	byHost := make(map[string][]*deploy.Materialized, len(hosts))
	for _, h := range hosts {
		n := len(targets[h])
		byHost[h], ms = ms[:n:n], ms[n:]
	}
	return byHost, nil
}

// eachHost calls f for each host concurrently, then prints what each call
// wrote, host by host.
func eachHost(ctx context.Context, hosts []string, f func(host string, out io.Writer) error) error {
	outs := make([]bytes.Buffer, len(hosts))
	errs := make([]error, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() { errs[i] = f(h, &outs[i]) })
	}
	wg.Wait()

	var failed int
	for i, h := range hosts {
		os.Stdout.Write(outs[i].Bytes())
		if errs[i] != nil {
			clog.FromContext(ctx).Error("failed", "host", h, "error", errs[i])
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("failed on %d of %d hosts", failed, len(hosts))
	}
	return nil
}

// withSession connects to host, installs the agent, and calls f.
func withSession(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, host string,
	f func(*deploy.Session) error) error {
	sess, closeSess, err := openSession(ctx, cfg, d, s, host)
	if err != nil {
		return err
	}
	defer closeSess()
	return f(sess)
}

// openSession connects to host and installs the agent, as withSession does,
// for a caller keeping the session across steps: each connection signs once,
// which a security key asks a touch for. closeSess closes it.
func openSession(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, host string) (sess *deploy.Session, closeSess func(), err error) {
	h := s.Hosts[host]
	conn, err := dialHost(ctx, cfg, h, host)
	if err != nil {
		return nil, nil, err
	}
	sess, err = d.Connect(ctx, conn, host, h.Platform)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return sess, func() { conn.Close() }, nil
}

// dialHost connects to the host name over SSH, through its bastion if it has
// one. What the connection logs, such as asking to touch a security key,
// names the host.
func dialHost(ctx context.Context, cfg *config, h spec.Host, name string) (*transport.SSH, error) {
	b, err := bastions.Decode(h.SSH.Bastion)
	if err != nil {
		return nil, err
	}
	ctx = clog.WithLogger(ctx, clog.FromContext(ctx).With("host", name))
	return transport.Dial(ctx, h.SSH.Host, h.SSH.User, cfg.SSHAuthSock, b)
}

func sshProxyCmd(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "ssh-proxy <host>",
		Short: "Connect stdin and stdout to a host's SSH port, through its bastion: ssh's ProxyCommand",
		Long: `Connect stdin and stdout to a host's SSH port, through its bastion if it has
one, for ssh to speak over. In ~/.ssh/config:

  Host 10.20.0.10
    ProxyCommand hl host ssh-proxy relay`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			h, ok := s.Hosts[args[0]]
			if !ok {
				return fmt.Errorf("no host %q (hosts: %v)", args[0], s.HostNames())
			}
			b, err := bastions.Decode(h.SSH.Bastion)
			if err != nil {
				return err
			}
			ctx = clog.WithLogger(ctx, clog.FromContext(ctx).With("host", args[0]))
			conn, err := transport.Proxy(ctx, h.SSH.Host, cfg.SSHAuthSock, b)
			if err != nil {
				return err
			}
			defer conn.Close()

			// ssh closes stdin when it's done; the host closes the connection.
			done := make(chan error, 2)
			go func() {
				_, err := io.Copy(conn, cmd.InOrStdin())
				done <- err
			}()
			go func() {
				_, err := io.Copy(cmd.OutOrStdout(), conn)
				done <- err
			}()
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				return nil
			}
		},
	}
}

// printReports prints each bundle's report; reps is empty when the agent
// failed before reporting.
func printReports(out io.Writer, ms []*deploy.Materialized, reps []*wire.Report) {
	for i, rep := range reps {
		deploy.Print(out, label(ms[i].Resolved), ms[i], rep, color())
	}
}

// color reports whether to color output: when it goes to a terminal, unless
// NO_COLOR is set (no-color.org).
var color = sync.OnceValue(func() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
})

func label(r *wire.Resolved) string {
	if r.Scope == wire.ScopeHost {
		return r.Host
	}
	return r.Scope + " on " + r.Host
}

func serviceNames(s *spec.Spec) []string {
	return slices.Sorted(maps.Keys(s.Services))
}

func deployer(cfg *config) *deploy.Deployer {
	return &deploy.Deployer{
		Secrets: secrets.Providers{
			"op":  secrets.OnePassword{Account: cfg.OPAccount},
			"env": secrets.Env{},
		},
		HTTP:     http.DefaultClient,
		CacheDir: cfg.Cache,
		Agent:    agentbin.For,
	}
}
