package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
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
	apt := bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}
	host := &wire.Resolved{Host: "test", Scope: wire.ScopeHost, Platform: apt, Packages: []string{"nfs-common", "restic"}}
	svc, b := svcSpec()
	svc.Platform = apt
	svc.Packages = []string{"podman", "restic"}
	bundles := []*wire.Resolved{host, svc}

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

// transactionalUpdates returns the transactional-update commands among cmds.
func transactionalUpdates(cmds []string) []string {
	var out []string
	for _, c := range cmds {
		if strings.HasPrefix(c, "transactional-update") {
			out = append(out, c)
		}
	}
	return out
}

// On MicroOS, missing packages go into a new snapshot and stop the apply
// before anything else changes, and a snapshot waiting for a reboot installs
// nothing more; once the host boots into it, the apply goes through.
func TestTransactionalPackages(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	sys.packages["podman"] = true
	svc, b := svcSpec()
	svc.Platform = bundle.Platform{Init: bundle.Systemd, Packages: bundle.Transactional}
	svc.Packages = []string{"podman", "restic", "dhcp-client"}

	report, err := fx.reconcile(svc, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", changes(report)[:2], []string{"create package restic", "create package dhcp-client"})
	if got := sys.take(); !slices.Contains(got, "rpm -qa --qf %{NAME}\n") {
		t.Errorf("dry run ran %q, want an rpm query", got)
	}

	if _, err := fx.reconcile(svc, b, false); !errors.Is(err, ErrReboot) {
		t.Fatalf("apply = %v, want ErrReboot", err)
	}
	cmds := sys.take()
	assertEqual(t, "commands", transactionalUpdates(cmds), []string{"transactional-update --non-interactive pkg install restic dhcp-client"})
	if slices.ContainsFunc(cmds, func(c string) bool { return strings.HasPrefix(c, "useradd") }) {
		t.Errorf("ran %q before the reboot", cmds)
	}

	fx.write(rebootNeeded, "", 0o644)
	if _, err := fx.reconcile(svc, b, false); !errors.Is(err, ErrReboot) {
		t.Fatalf("apply with a snapshot waiting = %v, want ErrReboot", err)
	}
	if got := transactionalUpdates(sys.take()); got != nil {
		t.Errorf("ran %q with a snapshot waiting", got)
	}

	// The host booted into the snapshot.
	if err := os.Remove(filepath.Join(fx.root, rebootNeeded)); err != nil {
		t.Fatal(err)
	}
	sys.packages["restic"], sys.packages["dhcp-client"] = true, true
	if _, err := fx.reconcile(svc, b, false); err != nil {
		t.Fatal(err)
	}
	if got := transactionalUpdates(sys.take()); got != nil {
		t.Errorf("ran %q with every package installed", got)
	}
}
