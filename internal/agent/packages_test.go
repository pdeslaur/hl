package agent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

const dpkgQuery = "dpkg-query -W -f ${Package}\t${db:Status-Status}\n"

// apts returns the apt-get commands among cmds.
func apts(cmds []string) []string {
	var out []string
	for _, c := range cmds {
		if strings.Contains(c, "apt-get") {
			out = append(out, c)
		}
	}
	return out
}

// Missing packages are reported first and installed before anything else,
// once even when two bundles need them; installed ones need no apt-get.
func TestPackages(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	sys.packages["podman"] = true
	host := &bundle.Resolved{Host: "test", Scope: bundle.ScopeHost, Packages: []string{"nfs-common", "restic"}}
	svc, b := svcSpec()
	svc.Packages = []string{"podman", "restic"}
	bundles := []*bundle.Resolved{host, svc}

	reports, err := fx.agent.Reconcile(context.Background(), bundles, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "host changes", changes(reports[0]), []string{"create package nfs-common", "create package restic"})
	if got := changes(reports[1]); slices.ContainsFunc(got, func(c string) bool { return strings.Contains(c, "package") }) {
		t.Errorf("service changes = %q, want restic with the host's and podman installed", got)
	}
	if got := apts(sys.take()); got != nil {
		t.Errorf("dry run ran %q", got)
	}

	if _, err := fx.agent.Reconcile(context.Background(), bundles, b, false); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	assertEqual(t, "first commands", cmds[:3], []string{
		dpkgQuery,
		"env DEBIAN_FRONTEND=noninteractive apt-get -q update",
		"env DEBIAN_FRONTEND=noninteractive apt-get -q install -y nfs-common restic",
	})

	reports, err = fx.agent.Reconcile(context.Background(), bundles, &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := apts(sys.take()); got != nil {
		t.Errorf("ran %q with every package installed", got)
	}
	assertEqual(t, "host changes", changes(reports[0]), []string(nil))
}

// Without packages, dpkg isn't asked.
func TestNoPackages(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, _ := svcSpec()
	if _, err := fx.reconcile(res, &blobs{}, true); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sys.take(), dpkgQuery) {
		t.Error("asked dpkg without packages")
	}
}
