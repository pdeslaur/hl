package cli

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
	"sync"

	"github.com/chainguard-dev/clog"
	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bastions"
	// The bastion providers hl ships, which register themselves. Only cli imports
	// them, so every hl binary gets them.
	_ "github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agentbin"
	"github.com/pdeslaur/hl/internal/compile"
	"github.com/pdeslaur/hl/internal/console"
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
			for _, name := range workloadNames(s) {
				b, err := compile.Workload(s, name)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "%s on %s: %d files, %d units\n", name, b.Host, len(b.Files), len(b.Units))
			}
			if err := checkHosts(s, s.HostNames()); err != nil {
				return err
			}
			warnings, err := compile.Warnings(s, serviceNames(s))
			if err != nil {
				return err
			}
			wWarnings, err := compile.WorkloadWarnings(s, workloadNames(s))
			if err != nil {
				return err
			}
			for _, w := range append(warnings, wWarnings...) {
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
			if err := printWarnings(cmd.OutOrStdout(), s, args, compile.Warnings); err != nil {
				return err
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
	var yes bool
	cmd := &cobra.Command{
		Use:   "apply [service...]",
		Short: "Apply services; never touches a host's own layer",
		Long: `Apply services, every one of them by default. A host's own layer
(hl host apply) is never applied here, so a service deploy can't change a
host's networking.

Without --yes, it plans first, prints the plan and asks whether to apply it,
over the same connections. The agent applies the spec as it finds each host
then: what changed on a host since the plan is reconciled too.`,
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
				args = serviceNames(s)
			}
			for _, a := range args {
				if _, ok := s.Hosts[a]; ok {
					return fmt.Errorf("%q is a host: use hl host apply", a)
				}
			}
			targets, err := resolve(s, args)
			if err != nil {
				return err
			}
			if err := printWarnings(cmd.OutOrStdout(), s, args, compile.Warnings); err != nil {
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
			// Whether services new to a host still run on another is checked
			// before the plan, or before the apply with --yes.
			plan := func(h string, out io.Writer) (bool, error) {
				sess, err := ss.get(ctx, h)
				if err != nil {
					return false, err
				}
				if err := checkNotElsewhere(ctx, cfg, s, sess, byHost[h]); err != nil {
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
				if yes {
					if err := checkNotElsewhere(ctx, cfg, s, sess, byHost[h]); err != nil {
						return err
					}
				}
				return applyBundles(ctx, cfg, s, sess, byHost[h], out)
			}
			return planAndApply(ctx, cmd.OutOrStdout(), hosts, yes, askApply, plan, apply)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "apply without planning first and asking")
	return cmd
}

func hostApplyCmd(cfg *config) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "apply [host...]",
		Short: "Apply hosts' own layers",
		Long: `Apply hosts' own layers concurrently, every host by default.
Their services are applied with hl apply.

Without --yes, it plans first, prints the plan and asks whether to apply it,
over the same connections, as hl apply does. A host needing a reboot to
finish installing packages is asked about either way.`,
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
				args = s.HostNames()
			}
			return applyHosts(ctx, cfg, s, args, yes)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "apply without planning first and asking")
	return cmd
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
	if err := checkHosts(s, names); err != nil {
		return nil, err
	}
	return targets, nil
}

// applyHosts applies the hosts' layers concurrently, after planning them and
// asking unless yes. Their secrets are resolved first, with one call. Hosts
// that need a reboot to finish installing packages are prompted and
// re-applied sequentially once the parallel pass finishes.
func applyHosts(ctx context.Context, cfg *config, s *spec.Spec, names []string, yes bool) error {
	targets, err := hostTargets(s, names)
	if err != nil {
		return err
	}
	d := deployer(cfg)
	byHost, err := materializeByHost(ctx, d, names, targets)
	if err != nil {
		return err
	}
	var (
		mu          sync.Mutex
		needsReboot []string
	)
	ss := newSessions(cfg, d, s)
	defer ss.close()
	plan := func(name string, out io.Writer) (bool, error) {
		sess, err := ss.get(ctx, name)
		if err != nil {
			return false, err
		}
		reps, err := sess.Plan(ctx, byHost[name])
		printReports(out, byHost[name], reps)
		return slices.ContainsFunc(reps, deploy.Changed), err
	}
	apply := func(name string, out io.Writer) error {
		sess, err := ss.get(ctx, name)
		if err != nil {
			return err
		}
		err = applyBundles(ctx, cfg, s, sess, byHost[name], out)
		if errors.Is(err, deploy.ErrReboot) {
			mu.Lock()
			needsReboot = append(needsReboot, name)
			mu.Unlock()
			return nil
		}
		return err
	}
	parallelErr := planAndApply(ctx, os.Stdout, names, yes, askApply, plan, apply)
	slices.Sort(needsReboot)
	var rebootErrs []error
	for _, name := range needsReboot {
		if err := rebootAndReapply(ctx, cfg, d, s, name, byHost[name]); err != nil {
			rebootErrs = append(rebootErrs, err)
		}
	}
	return errors.Join(parallelErr, errors.Join(rebootErrs...))
}

// rebootAndReapply offers to reboot a host that returned deploy.ErrReboot,
// waits for it to come back, and applies ms again until they converge.
func rebootAndReapply(ctx context.Context, cfg *config, d *deploy.Deployer, s *spec.Spec, name string, ms []*deploy.Materialized) error {
	h := s.Hosts[name]
	for {
		if !confirm(fmt.Sprintf("%s needs a reboot to finish installing packages. Reboot it now?", name)) {
			return fmt.Errorf("%w: reboot %s, then hl host apply %s", deploy.ErrReboot, name, name)
		}
		if err := rebootHost(ctx, cfg, h, name); err != nil {
			return err
		}
		err := withSession(ctx, cfg, d, s, name, func(sess *deploy.Session) error {
			return applyBundles(ctx, cfg, s, sess, ms, os.Stdout)
		})
		if !errors.Is(err, deploy.ErrReboot) {
			return err
		}
	}
}

// applyBundles observes and applies ms, prints the reports, and saves the
// public keys they carry, even when the apply fails.
func applyBundles(ctx context.Context, cfg *config, s *spec.Spec, sess *deploy.Session, ms []*deploy.Materialized, out io.Writer) error {
	obs, err := sess.Observe(ctx, ms)
	if err != nil {
		return err
	}
	reps, err := sess.Apply(ctx, ms, obs)
	printReports(out, ms, reps)
	return errors.Join(err, savePublicKeys(cfg.Spec, s, out, ms, reps))
}

// resolve compiles the services named by args, grouped by host.
func resolve(s *spec.Spec, args []string) (map[string][]*bundle.Bundle, error) {
	check := func(name string) error {
		if s.Services[name] == nil {
			return fmt.Errorf("%q is not a service in the spec", name)
		}
		return nil
	}
	return resolveTargets(s, args, check, compile.Service)
}

// resolveTargets compiles the services or workloads named by args, once each,
// grouped by host. It calls check on each name before compiling it.
func resolveTargets(s *spec.Spec, args []string, check func(name string) error,
	compileScope func(*spec.Spec, string) (*bundle.Bundle, error)) (map[string][]*bundle.Bundle, error) {
	targets := map[string][]*bundle.Bundle{}
	seen := map[string]bool{}
	for _, a := range args {
		if err := check(a); err != nil {
			return nil, err
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		b, err := compileScope(s, a)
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

// printWarnings prints the warnings of the named services or workloads, which
// warningsOf returns.
func printWarnings(out io.Writer, s *spec.Spec, names []string, warningsOf func(*spec.Spec, []string) ([]string, error)) error {
	warnings, err := warningsOf(s, names)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	return nil
}

// checkHosts refuses hosts where two bundles add the same file, including
// those of services and workloads that aren't being applied.
func checkHosts(s *spec.Spec, hosts []string) error {
	for _, h := range hosts {
		if err := compile.CheckHost(s, h); err != nil {
			return err
		}
	}
	return nil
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
func dialHost(ctx context.Context, cfg *config, h spec.Host, name string) (transport.Conn, error) {
	if cfg.dial != nil {
		return cfg.dial(name)
	}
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
		deploy.Print(out, ms[i].Resolved.Host, ms[i], rep, color())
	}
}

// color reports whether to color output.
var color = sync.OnceValue(func() bool { return console.UseColor(os.Stdout) })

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
