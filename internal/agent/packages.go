package agent

import (
	"bufio"
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

// installedPackages returns the Debian packages dpkg reports installed.
func (a *Agent) installedPackages(ctx context.Context) (map[string]bool, error) {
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

// planPackages adds to each plan the packages its bundle needs that aren't
// installed, asking dpkg once. A package several bundles need is installed
// and reported with the first.
func (a *Agent) planPackages(ctx context.Context, bundles []*bundle.Resolved, plans []*plan) error {
	var needed bool
	for _, res := range bundles {
		needed = needed || len(res.Packages) > 0
	}
	if !needed {
		return nil
	}
	installed, err := a.installedPackages(ctx)
	if err != nil {
		return err
	}
	for i, res := range bundles {
		var changes []bundle.Change
		for _, pkg := range res.Packages {
			if installed[pkg] {
				continue
			}
			installed[pkg] = true
			plans[i].packages = append(plans[i].packages, pkg)
			changes = append(changes, bundle.Change{Kind: bundle.Create, Path: "package " + pkg})
		}
		plans[i].report.Changes = append(changes, plans[i].report.Changes...)
	}
	return nil
}

// installPackages installs packages with apt-get, refreshing its lists first.
func (a *Agent) installPackages(ctx context.Context, packages []string) error {
	if len(packages) == 0 {
		return nil
	}
	apt := []string{"DEBIAN_FRONTEND=noninteractive", "apt-get", "-q"}
	if err := a.System.Run(ctx, "env", slices.Concat(apt, []string{"update"})...); err != nil {
		return err
	}
	if err := a.System.Run(ctx, "env", slices.Concat(apt, []string{"install", "-y"}, packages)...); err != nil {
		return err
	}
	clog.FromContext(ctx).Info("installed packages", "packages", packages)
	return nil
}
