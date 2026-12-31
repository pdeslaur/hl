package agent

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

var podman570 = bundle.Requirement{Program: "podman", MinVersion: "5.7.0"}

// A required program older than its minimum fails before anything changes,
// in a dry run too.
func TestRequiresOlder(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		t.Run(fmt.Sprint("dry run ", dryRun), func(t *testing.T) {
			fx, sys := newSystemdFixture(t)
			sys.packages["podman"], sys.versions = true, map[string]string{"podman": "5.4.2"}
			res, b := svcSpec()
			res.Requires = []bundle.Requirement{podman570}
			_, err := fx.reconcile(res, b, dryRun)
			if err == nil || !strings.Contains(err.Error(), "podman 5.4.2 is older than 5.7.0, which hl requires") {
				t.Fatalf("err = %v", err)
			}
			if cmds := sys.take(); !slices.Equal(cmds, []string{"podman --version"}) {
				t.Errorf("ran %q, want the version check alone", cmds)
			}
		})
	}
}

func TestRequiresMet(t *testing.T) {
	for _, v := range []string{"5.7.0", "5.10.1", "6.2.0"} {
		fx, sys := newSystemdFixture(t)
		sys.packages["podman"], sys.versions = true, map[string]string{"podman": v}
		res, b := svcSpec()
		res.Requires = []bundle.Requirement{podman570}
		if _, err := fx.reconcile(res, b, false); err != nil {
			t.Errorf("podman %s: %v", v, err)
		}
	}
}

// A program a planned package installs is checked once installed: a dry
// run doesn't fail for it missing.
func TestRequiresInstalledPackage(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	sys.versions = map[string]string{"podman": "5.7.0"}
	apt := bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}
	res, b := svcSpec()
	res.Platform, res.Packages, res.Requires = apt, []string{"podman"}, []bundle.Requirement{podman570}
	if _, err := fx.reconcile(res, &blobs{}, true); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	install := slices.IndexFunc(cmds, func(c string) bool { return strings.Contains(c, "apt-get -q install") })
	check := slices.Index(cmds, "podman --version")
	if install < 0 || check < install {
		t.Errorf("commands %q: want podman checked once installed", cmds)
	}
}

// The host's quadlet generator checks each bundle user's units; one it
// can't convert stops the apply before any unit runs, again on the next
// apply though nothing changed. The managers reload first: the next apply
// wouldn't retry a reload the failure skipped.
func TestQuadletGenerator(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	fx.write(userGenerator, "", 0o755)
	res, b := svcSpec()
	gen := fmt.Sprintf("runuser -u svc -- env -C /home/svc XDG_RUNTIME_DIR=/run/user/%d %s -dryrun", os.Getuid(), userGenerator)
	sys.fail[gen] = true

	_, err := fx.reconcile(res, b, false)
	if err == nil || !strings.Contains(err.Error(), "svc's quadlets") || !strings.Contains(err.Error(), "unsupported key 'ShmSize'") {
		t.Fatalf("err = %v", err)
	}
	cmds := sys.take()
	check := slices.Index(cmds, gen)
	if check < 0 {
		t.Errorf("commands %q lack the generator", cmds)
	}
	for _, reload := range []string{"systemctl daemon-reload", "systemctl --user -M svc@.host daemon-reload"} {
		if i := slices.Index(cmds, reload); i < 0 || i > check {
			t.Errorf("commands %q: want %q before the generator", cmds, reload)
		}
	}
	if slices.ContainsFunc(cmds, func(c string) bool { return strings.Contains(c, "restart") || strings.Contains(c, " start ") }) {
		t.Errorf("commands %q started units", cmds)
	}

	res, _ = svcSpec()
	if _, err := fx.reconcile(res, &blobs{}, false); err == nil {
		t.Error("a second apply, changing nothing, started the units")
	}

	delete(sys.fail, gen)
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
}
