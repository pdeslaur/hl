package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

const sshdConf = "/etc/ssh/sshd_config.d/00-hl.conf"

// newSSHDFixture is a host where ssh.sshd was applied, and the name of its SSH
// server's unit.
func newSSHDFixture(t *testing.T, packages bundle.PackageManager) (*fixture, *fakeSystem, string) {
	t.Helper()
	b := &bundle.Bundle{}
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd, Packages: packages}}
	if err := new(sshd.SSHD).Render(host, modules.NewBuilder(b, "ssh", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 1 || b.Files[0].Path != sshdConf || len(b.Units) != 1 {
		t.Fatalf("ssh.sshd renders files %+v and units %+v, want %s and one unit", b.Files, b.Units, sshdConf)
	}
	fx, sys := newSystemdFixture(t)
	s := spec{scope: wire.ScopeHost, files: map[string]file{sshdConf: {data: "PasswordAuthentication no\n", mode: 0o644}}}
	res := s.resolved()
	res.Files[0].Unit = b.Files[0].Unit
	res.Files[0].Reloads = b.Files[0].Reloads
	res.Units = b.Units
	if _, err := fx.reconcile(res, s.blobs(), false); err != nil {
		t.Fatal(err)
	}
	sys.take()
	return fx, sys, b.Units[0].Name
}

// The SSH server goes back to the distribution's settings without being
// stopped, which would lock the operator out.
func TestRemovedSSHDRestarts(t *testing.T) {
	for _, packages := range []bundle.PackageManager{bundle.Apt, bundle.Transactional} {
		t.Run(string(packages), func(t *testing.T) {
			fx, sys, unit := newSSHDFixture(t, packages)
			restart := "systemctl restart " + unit
			sys.running = func(cmd string) {
				if cmd == restart {
					fx.assertMissing(sshdConf)
				}
			}
			empty := &wire.Resolved{Host: "test", Scope: wire.ScopeHost}

			dry, err := fx.reconcile(empty, &blobs{}, true)
			if err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "planned changes", changes(dry), []string{"remove " + sshdConf})
			assertEqual(t, "planned actions", dry.Actions, []wire.Action{{Unit: unit, Verb: "restart"}})
			assertEqual(t, "commands of the dry run", len(sys.take()), 0)

			if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "commands", sys.take(), []string{restart})

			// Once removed, there's nothing left to do.
			if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "commands of a second apply", len(sys.take()), 0)
		})
	}
}

// A drop-in that can't be deleted leaves the server running as it is: here, a
// directory with a file in it took the drop-in's place.
func TestFailedSSHDRemovalLeavesServerAlone(t *testing.T) {
	fx, sys, _ := newSSHDFixture(t, bundle.Transactional)
	if err := os.Remove(filepath.Join(fx.root, sshdConf)); err != nil {
		t.Fatal(err)
	}
	fx.write(sshdConf+"/file", "", 0o644)
	if _, err := fx.reconcile(&wire.Resolved{Host: "test", Scope: wire.ScopeHost}, &blobs{}, false); err == nil {
		t.Error("a failed removal wasn't reported")
	}
	assertEqual(t, "commands", len(sys.take()), 0)
}

// Only a system unit that hl neither enabled nor wrote is the distribution's.
func TestForeignUnit(t *testing.T) {
	system := bundle.Manager{Init: bundle.Systemd}
	user := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	m := &wire.Manifest{Files: map[string]wire.ManifestFile{
		"/etc/foreign.conf":                         {Unit: "foreign.service"},
		"/etc/systemd/system/unnamed.service":       {Reloads: &system},
		"/etc/containers/systemd/quadlet.container": {Unit: "quadlet.service", Reloads: &system},
		"/home/svc/units/foreign.service":           {Unit: "foreign.service", Reloads: &user},
	}}
	for _, tt := range []struct {
		name string
		unit bundle.Unit
		want bool
	}{
		{"configured only", bundle.Unit{Manager: system, Name: "foreign.service"}, true},
		{"enabled", bundle.Unit{Manager: system, Name: "foreign.service", Enable: true}, false},
		{"unit file", bundle.Unit{Manager: system, Name: "unnamed.service"}, false},
		{"quadlet", bundle.Unit{Manager: system, Name: "quadlet.service"}, false},
		{"user unit", bundle.Unit{Manager: user, Name: "other.service"}, false},
		{"init script", bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50svc"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertEqual(t, "foreign", foreignUnit(tt.unit, m), tt.want)
		})
	}
}
