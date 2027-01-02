package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

const restartSSHD = "systemctl restart sshd.service"

// sshdSpec is a host layer whose sshd.service comes after another unit, each
// with a file of its own.
func sshdSpec() (*wire.Resolved, *blobs) {
	system := bundle.Manager{Init: bundle.Systemd}
	s := spec{
		files: map[string]file{
			"/etc/ssh/sshd_config.d/00-hl.conf": {data: "PasswordAuthentication no\n", mode: 0o600, unit: "sshd.service"},
			"/etc/systemd/system/lego.service":  {data: "[Service]\n", mode: 0o644},
		},
		units: []bundle.Unit{
			{Manager: system, Name: "lego.service", OnChange: bundle.Start},
			{Manager: system, Name: "sshd.service", OnChange: bundle.Restart},
		},
	}
	res := s.resolved()
	for i, f := range res.Files {
		if strings.HasPrefix(f.Path, "/etc/systemd/") {
			res.Files[i].Reloads = &system
		}
	}
	return res, s.blobs()
}

// interrupt applies res and ends the apply, as a killed agent would, when it
// runs cmd. Only what the apply runs on its own goroutine can be interrupted:
// the system manager's reload and the host layer's units.
func (fx *fixture) interrupt(sys *fakeSystem, cmd string, res *wire.Resolved, b Blobs) {
	fx.t.Helper()
	type killed struct{}
	sys.running = func(c string) {
		if c == cmd {
			panic(killed{})
		}
	}
	defer func() {
		sys.running = nil
		sys.take()
		if r := recover(); r != (killed{}) {
			fx.t.Fatalf("the apply wasn't interrupted at %q: %v", cmd, r)
		}
	}()
	fx.reconcile(res, b, false)
}

// restarts returns the units the report restarts.
func restarts(r *wire.Report) []string {
	var units []string
	for _, a := range r.Actions {
		if a.Verb == "restart" {
			units = append(units, a.Unit)
		}
	}
	return units
}

// owed returns the keys of the restarts the manifest records.
func (fx *fixture) owed() []string {
	fx.t.Helper()
	m, err := fx.agent.Manifest()
	if err != nil {
		fx.t.Fatal(err)
	}
	var keys []string
	for k := range m.Restarts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// assertOwedOnce checks that a dry run lists the units' restarts and nothing
// written, without changing the manifest, that the next apply does them, and
// that the one after has nothing to do. It returns the next apply's commands.
func (fx *fixture) assertOwedOnce(sys *fakeSystem, res *wire.Resolved, units ...string) []string {
	fx.t.Helper()
	fx.assertOwed(res, units...)
	sys.take()
	rep, err := fx.reconcile(res, &blobs{}, false)
	if err != nil {
		fx.t.Fatal(err)
	}
	assertEqual(fx.t, "the next apply's restarts", restarts(rep), units)
	cmds := sys.take()

	fx.assertOwed(res)
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		fx.t.Fatal(err)
	}
	for _, c := range sys.take() {
		if strings.Contains(c, " restart ") || strings.Contains(c, "daemon-reload") {
			fx.t.Errorf("with nothing owed, an apply ran %q", c)
		}
	}
	return cmds
}

func (fx *fixture) assertOwed(res *wire.Resolved, units ...string) {
	fx.t.Helper()
	before := fx.read("/state/manifest.json")
	dry, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		fx.t.Fatal(err)
	}
	for _, c := range dry.Changes {
		if c.Writes() {
			fx.t.Errorf("planned %s %s, want no writes", c.Kind, c.Path)
		}
	}
	assertEqual(fx.t, "planned restarts", restarts(dry), units)
	if after := fx.read("/state/manifest.json"); after != before {
		fx.t.Errorf("the dry run changed the manifest:\n%s\nwas\n%s", after, before)
	}
}

func TestInterruptedApplyOwesRestart(t *testing.T) {
	for _, tc := range []struct{ name, at string }{
		{"at the reload", "systemctl daemon-reload"},
		{"at an earlier unit", "systemctl start lego.service"},
		{"at the restart", restartSSHD},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, sys := newSystemdFixture(t)
			res, b := sshdSpec()
			fx.interrupt(sys, tc.at, res, b)
			cmds := fx.assertOwedOnce(sys, res, "sshd.service")
			assertOrder(t, cmds, "systemctl daemon-reload", restartSSHD)
		})
	}
}

// The restart is on disk before any file is replaced: here the second file's
// rename fails, before the manifest listing the files is written.
func TestOwedRestartPrecedesFiles(t *testing.T) {
	fx, _ := newSystemdFixture(t)
	res, b := sshdSpec()
	// A directory in the way of the last file.
	last := filepath.Join(fx.root, res.Files[len(res.Files)-1].Path)
	if err := os.MkdirAll(filepath.Join(last, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.reconcile(res, b, false); err == nil {
		t.Fatal("the apply replaced a directory")
	}
	assertEqual(t, "owed", fx.owed(), []string{"systemd//sshd.service"})

	if err := os.RemoveAll(last); err != nil {
		t.Fatal(err)
	}
	_, b = sshdSpec()
	rep, err := fx.reconcile(res, b, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "restarts", restarts(rep), []string{"sshd.service"})
	fx.assertOwed(res)
}

func TestFailedRestartIsOwed(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := sshdSpec()
	sys.fail[restartSSHD] = true
	for range 2 {
		if _, err := fx.reconcile(res, b, false); err == nil {
			t.Fatal("the failed restart didn't fail the apply")
		}
		fx.assertOwed(res, "sshd.service")
	}
	delete(sys.fail, restartSSHD)
	fx.assertOwedOnce(sys, res, "sshd.service")
}

// A restart after a failed reload may use the old unit file.
func TestRestartWithoutReloadIsOwed(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := sshdSpec()
	sys.fail["systemctl daemon-reload"] = true
	if _, err := fx.reconcile(res, b, false); err == nil {
		t.Fatal("the failed reload didn't fail the apply")
	}
	delete(sys.fail, "systemctl daemon-reload")
	assertOrder(t, fx.assertOwedOnce(sys, res, "sshd.service"), "systemctl daemon-reload", restartSSHD)
}

// A failed quadlet check ends the apply before any unit runs, the host
// layer's included.
func TestFailedQuadletCheckOwesRestarts(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	fx.write(userGenerator, "", 0o755)
	host, hb := sshdSpec()
	svc, sb := svcSpec()
	both := []*wire.Resolved{host, svc}
	name, args := asUser(svc.Users[0], userGenerator, "-dryrun")
	check := strings.Join(append([]string{name}, args...), " ")
	sys.fail[check] = true

	_, err := fx.agent.Reconcile(context.Background(), both, &blobs{entries: append(hb.entries, sb.entries...)}, false)
	if err == nil || !strings.Contains(err.Error(), "svc's quadlets") {
		t.Fatalf("err = %v, want the quadlet check's", err)
	}
	// Applying one scope keeps what the other is owed.
	fx.assertOwedOnce(sys, host, "sshd.service")
	assertEqual(t, "owed", fx.owed(), []string{"systemd//network-svc.service", "systemd/svc/svc-pod.service"})

	delete(sys.fail, check)
	cmds := fx.assertOwedOnce(sys, svc, "network-svc.service", "svc-pod.service")
	assertOrder(t, cmds, "systemctl --user -M svc@.host daemon-reload", "systemctl --user -M svc@.host restart svc-pod.service")
}

// A scope whose first apply ended before the manifest listed its units keeps
// its restarts when another scope applies.
func TestOwedRestartOfUnlistedUnitIsKept(t *testing.T) {
	fx, _ := newSystemdFixture(t)
	const key = "systemd/svc/svc-pod.service"
	if err := os.MkdirAll(filepath.Join(fx.root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fx.agent.writeManifest(&wire.Manifest{Version: wire.ManifestVersion, Restarts: map[string]string{key: "svc"}}); err != nil {
		t.Fatal(err)
	}
	host, b := sshdSpec()
	if _, err := fx.reconcile(host, b, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "owed", fx.owed(), []string{key})
}

func TestOwedRestartLeavesWithItsUnit(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := sshdSpec()
	fx.interrupt(sys, restartSSHD, res, b)

	res.Units = res.Units[:1]
	res.Files = slices.DeleteFunc(res.Files, func(f wire.ResolvedFile) bool { return f.Unit == "sshd.service" })
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "owed", fx.owed(), []string(nil))
}

// failing makes the unit's script fail while the file it returns
// exists.
func (fx *fixture) failing(s spec, unit string) (flag string) {
	p := "/etc/init.d/" + unit
	f := s.files[p]
	flag = filepath.Join(fx.root, unit+".fail")
	f.data += "[ ! -e " + flag + " ]\n"
	s.files[p] = f
	return flag
}

func TestOwedRestartsOfPodAndContainer(t *testing.T) {
	fx := newFixture(t)
	s := fx.podSpec()
	podFails, proxyFails := fx.failing(s, "S50pod"), fx.failing(s, "S60proxy")
	fx.write("S50pod.fail", "", 0o644)
	if _, err := fx.reconcile(s.resolved(), s.blobs(), false); err == nil {
		t.Fatal("the pod's failed restart didn't fail the apply")
	}
	assertEqual(t, "owed after the pod failed", fx.owed(), []string{"initd//S50pod", "initd//S60proxy"})
	fx.units()

	// The pod's restart does its container's.
	if err := os.Remove(podFails); err != nil {
		t.Fatal(err)
	}
	fx.assertOwed(s.resolved(), "S50pod")
	fx.apply(s, false)
	assertEqual(t, "units", fx.units(), []string{"S50pod restart"})
	assertEqual(t, "owed after the pod restarted", fx.owed(), []string(nil))

	// A container's own restart leaves the pod alone.
	s.files["/data/Caddyfile.proxy"] = file{data: "proxy v2", mode: 0o644, unit: "S60proxy"}
	fx.write("S60proxy.fail", "", 0o644)
	if _, err := fx.reconcile(s.resolved(), s.blobs(), false); err == nil {
		t.Fatal("the container's failed restart didn't fail the apply")
	}
	if err := os.Remove(proxyFails); err != nil {
		t.Fatal(err)
	}
	fx.assertOwed(s.resolved(), "S60proxy")
	fx.apply(s, false)
	fx.assertOwed(s.resolved())
}

// A move holds the pod, then starts it with its data restored: that leaves no
// restart owed, whether or not one was before.
func TestMoveLeavesNoRestartOwed(t *testing.T) {
	for _, before := range []bool{false, true} {
		name := "none owed before"
		if before {
			name = "owed before"
		}
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			s := fx.podSpec()
			podFails := fx.failing(s, "S50pod")
			if before {
				fx.write("S50pod.fail", "", 0o644)
				if _, err := fx.reconcile(s.resolved(), s.blobs(), false); err == nil {
					t.Fatal("the pod's failed restart didn't fail the apply")
				}
				if err := os.Remove(podFails); err != nil {
					t.Fatal(err)
				}
			}
			fx.units()

			res := s.resolved()
			res.HoldMain = true
			if _, err := fx.reconcile(res, s.blobs(), false); err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "units while held", fx.units(), []string(nil))
			if owed := len(fx.owed()) > 0; owed != before {
				t.Errorf("owed while held = %v, want %v", owed, before)
			}

			fx.write("/etc/init.d/S50restore", fx.script("S50restore"), 0o755)
			if err := fx.agent.RunStopped(t.Context(), stoppedRun("S50restore")); err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "units", fx.units(), []string{"S50pod stop", "S50restore start", "S50pod start"})
			assertEqual(t, "owed", fx.owed(), []string(nil))
			fx.assertOwed(s.resolved())
		})
	}
}

// What RunStopped starts again must read the unit files an interrupted apply
// wrote but never reloaded.
func TestRunStoppedReloadsForOwedRestart(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	res.Units[1].Main = true
	reload := "systemctl --user -M svc@.host daemon-reload"
	sys.fail[reload] = true
	if _, err := fx.reconcile(res, b, false); err == nil {
		t.Fatal("the failed reload didn't fail the apply")
	}
	delete(sys.fail, reload)
	sys.take()

	backup := bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: "svc-backup.service"}
	if err := fx.agent.RunStopped(t.Context(), wire.StoppedRun{Scope: "svc", Unit: backup}); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands", sys.take(), []string{
		reload,
		"systemctl --user -M svc@.host stop svc-pod.service",
		"systemctl start svc-backup.service",
		"systemctl --user -M svc@.host start svc-pod.service",
	})
	assertEqual(t, "owed", fx.owed(), []string(nil))
}
