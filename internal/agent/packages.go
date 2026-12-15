package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// rebootNeeded is where transactional-update marks a snapshot waiting for a
// reboot.
const rebootNeeded = "/run/reboot-needed"

// ErrReboot stops an apply that installed packages into a new snapshot: they
// are there once the host boots into it.
var ErrReboot = errors.New("reboot the host, then apply again")

// installedPackages returns the packages the package manager reports
// installed.
func (a *Agent) installedPackages(ctx context.Context, pm bundle.PackageManager) (map[string]bool, error) {
	switch pm {
	case bundle.Apt:
		return a.dpkgPackages(ctx)
	case bundle.Transactional:
		return a.rpmPackages(ctx)
	}
	return nil, fmt.Errorf("no package manager to install packages with")
}

// dpkgPackages returns the Debian packages dpkg reports installed.
func (a *Agent) dpkgPackages(ctx context.Context) (map[string]bool, error) {
	out, err := a.System.Command(ctx, nil, "dpkg-query", "-W", "-f", "${Package}\t${db:Status-Status}\n")
	if err != nil {
		return nil, err
	}
	installed := map[string]bool{}
	s := bufio.NewScanner(bytes.NewReader(out))
	for s.Scan() {
		// A package installed for several architectures appears once per
		// architecture.
		if name, status, ok := strings.Cut(s.Text(), "\t"); ok && status == "installed" {
			installed[name] = true
		}
	}
	return installed, s.Err()
}

// rpmPackages returns the packages rpm reports installed in the running
// snapshot.
func (a *Agent) rpmPackages(ctx context.Context) (map[string]bool, error) {
	out, err := a.System.Command(ctx, nil, "rpm", "-qa", "--qf", "%{NAME}\n")
	if err != nil {
		return nil, err
	}
	installed := map[string]bool{}
	for name := range strings.Lines(string(out)) {
		installed[strings.TrimSpace(name)] = true
	}
	return installed, nil
}

// planPackages adds to each plan the packages its bundle needs that aren't
// installed, asking the package manager once. A package several bundles need
// is installed and reported with the first.
func (a *Agent) planPackages(ctx context.Context, bundles []*wire.Resolved, plans []*plan) error {
	var needed bool
	for _, res := range bundles {
		needed = needed || len(res.Packages) > 0
	}
	if !needed {
		return nil
	}
	installed, err := a.installedPackages(ctx, bundles[0].Platform.Packages)
	if err != nil {
		return err
	}
	for i, res := range bundles {
		var changes []wire.Change
		for _, pkg := range res.Packages {
			if installed[pkg] {
				continue
			}
			installed[pkg] = true
			plans[i].packages = append(plans[i].packages, pkg)
			changes = append(changes, wire.Change{Kind: wire.Create, Path: "package " + pkg})
		}
		plans[i].report.Changes = append(changes, plans[i].report.Changes...)
	}
	return nil
}

// reconcilePackages installs the packages of bundles that are all
// PackagesOnly, and changes nothing else.
func (a *Agent) reconcilePackages(ctx context.Context, bundles []*wire.Resolved, dryRun bool) ([]*wire.Report, error) {
	plans := make([]*plan, len(bundles))
	reports := make([]*wire.Report, len(bundles))
	for i, res := range bundles {
		if !res.PackagesOnly {
			return nil, fmt.Errorf("%s: an apply installing packages only can't also apply bundles", res.Scope)
		}
		plans[i] = &plan{report: wire.Report{Scope: res.Scope, DryRun: dryRun}}
		reports[i] = &plans[i].report
	}
	if err := a.planPackages(ctx, bundles, plans); err != nil {
		return nil, fmt.Errorf("packages: %w", err)
	}
	var packages []string
	for _, p := range plans {
		packages = append(packages, p.packages...)
	}
	if dryRun || len(packages) == 0 {
		return reports, nil
	}
	if err := a.installPackages(ctx, bundles[0].Platform.Packages, packages); err != nil {
		return nil, fmt.Errorf("packages: %w", err)
	}
	return reports, nil
}

// installPackages installs packages with the platform's package manager.
// Installed with transactional-update, they are in a snapshot the running
// system doesn't see, so it returns ErrReboot.
func (a *Agent) installPackages(ctx context.Context, pm bundle.PackageManager, packages []string) error {
	switch pm {
	case bundle.Apt:
		apt := []string{"DEBIAN_FRONTEND=noninteractive", "apt-get", "-q"}
		if err := a.System.Run(ctx, "env", slices.Concat(apt, []string{"update"})...); err != nil {
			return err
		}
		if err := a.System.Run(ctx, "env", slices.Concat(apt, []string{"install", "-y"}, packages)...); err != nil {
			return err
		}
	case bundle.Transactional:
		// Another snapshot would start from the running one, without the
		// waiting snapshot's packages.
		if _, err := os.Stat(a.path(rebootNeeded)); err == nil {
			return fmt.Errorf("a snapshot is waiting for a reboot, without %v: %w", packages, ErrReboot)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := a.System.Run(ctx, "transactional-update", slices.Concat([]string{"--non-interactive", "pkg", "install"}, packages)...); err != nil {
			return err
		}
		clog.FromContext(ctx).Info("installed packages into a new snapshot", "packages", packages)
		return fmt.Errorf("installed %v into a new snapshot: %w", packages, ErrReboot)
	default:
		return fmt.Errorf("no package manager to install %v with", packages)
	}
	clog.FromContext(ctx).Info("installed packages", "packages", packages)
	return nil
}

// version matches the first x.y.z a program's --version prints.
var version = regexp.MustCompile(`\d+\.\d+\.\d+`)

// checkRequires checks the programs the bundles require against their
// minimum versions, but those a package in pending installs: they are
// checked once installed.
func (a *Agent) checkRequires(ctx context.Context, bundles []*wire.Resolved, pending map[string]bool) error {
	checked := map[bundle.Requirement]bool{}
	for _, res := range bundles {
		for _, r := range res.Requires {
			if checked[r] || pending[r.Program] {
				continue
			}
			checked[r] = true
			out, err := a.System.Command(ctx, nil, r.Program, "--version")
			if err != nil {
				return fmt.Errorf("%s %s or later is required: %w", r.Program, r.MinVersion, err)
			}
			v := version.FindString(string(out))
			if v == "" {
				return fmt.Errorf("%s %s or later is required; its version is unknown: %q", r.Program, r.MinVersion, strings.TrimSpace(string(out)))
			}
			if older(v, r.MinVersion) {
				return fmt.Errorf("%s %s is older than %s, which hl requires", r.Program, v, r.MinVersion)
			}
		}
	}
	return nil
}

// older reports whether version v, x.y.z, is older than min.
func older(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range 3 {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}

// userGenerator is podman's quadlet generator for users' managers.
const userGenerator = "/usr/lib/systemd/user-generators/podman-user-generator"

// checkQuadlets runs the host's own quadlet generator, dry, as each of
// users, failing on the units it can't convert: hl
// validates them with the podman it links, which may know keys the host's
// doesn't.
func (a *Agent) checkQuadlets(ctx context.Context, users []bundle.User) error {
	if _, err := os.Stat(a.path(userGenerator)); err != nil {
		return nil
	}
	for _, u := range users {
		_, err := a.System.Command(ctx, nil, "runuser", "-u", u.Name, "--",
			"env", "-C", u.Home, fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", u.UID),
			userGenerator, "-dryrun")
		if err != nil {
			return fmt.Errorf("%s's quadlets: %w", u.Name, err)
		}
	}
	return nil
}
