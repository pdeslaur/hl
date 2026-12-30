package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

// A service user owns its home and can plant symlinks anywhere in it. These
// tests plant them where the agent, running as root, writes or reads, and
// check nothing outside the home is touched.

func symlinkSpec() spec {
	return spec{
		scope: "svc",
		dirs: []bundle.Dir{
			{Path: "/home/svc/.config", Owner: owner, Mode: 0o755},
			{Path: "/home/svc/.config/systemd", Owner: owner, Mode: 0o755},
		},
		files: map[string]file{
			"/home/svc/.config/app.conf":    {data: "from hl\n", mode: 0o644},
			"/etc/systemd/system/x.service": {data: "[Service]\n", mode: 0o644},
		},
	}
}

func (fx *fixture) symlink(target, link string) {
	fx.t.Helper()
	full := filepath.Join(fx.root, link)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		fx.t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fixture) assertMode(p string, want os.FileMode) {
	fx.t.Helper()
	fi, err := os.Stat(filepath.Join(fx.root, p))
	if err != nil {
		fx.t.Fatal(err)
	}
	assertEqual(fx.t, p+" mode", fi.Mode().Perm(), want)
}

func (fx *fixture) assertMissing(p string) {
	fx.t.Helper()
	if _, err := os.Lstat(filepath.Join(fx.root, p)); !os.IsNotExist(err) {
		fx.t.Errorf("%s exists: %v", p, err)
	}
}

func TestSymlinkAtTempFile(t *testing.T) {
	for _, target := range []string{"absolute", "relative"} {
		t.Run(target, func(t *testing.T) {
			fx := newFixture(t)
			fx.write("/etc/victim", "root only\n", 0o600)
			link := filepath.Join(fx.root, "etc/victim")
			if target == "relative" {
				link = "../../../etc/victim"
			}
			fx.symlink(link, "/home/svc/.config/app.conf.hl-tmp")

			fx.apply(symlinkSpec(), false)
			assertEqual(t, "victim", fx.read("/etc/victim"), "root only\n")
			fx.assertMode("/etc/victim", 0o600)
			assertEqual(t, "app.conf", fx.read("/home/svc/.config/app.conf"), "from hl\n")
			fx.assertMissing("/home/svc/.config/app.conf.hl-tmp")
		})
	}
}

func TestSymlinkAtDirectory(t *testing.T) {
	for _, target := range []string{"absolute", "relative"} {
		t.Run(target, func(t *testing.T) {
			fx := newFixture(t)
			if err := os.MkdirAll(filepath.Join(fx.root, "etc/victim"), 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(fx.root, "etc/victim")
			if target == "relative" {
				link = "../../etc/victim"
			}
			fx.symlink(link, "/home/svc/.config")

			s := symlinkSpec()
			if _, err := fx.reconcile(s.resolved(), s.blobs(), false); err == nil {
				t.Error("apply succeeded through a symlink leaving the home")
			}
			fx.assertMissing("/etc/victim/app.conf")
			fx.assertMissing("/etc/victim/systemd")
			fx.assertMode("/etc/victim", 0o700)
		})
	}
}

func TestSymlinkAtFileLeaksNothing(t *testing.T) {
	fx := newFixture(t)
	fx.write("/etc/shadow", "root:$6$hash\n", 0o600)
	fx.symlink(filepath.Join(fx.root, "etc/shadow"), "/home/svc/.config/app.conf")

	rep := fx.apply(symlinkSpec(), true)
	for _, c := range rep.Changes {
		if len(c.Old) > 0 {
			t.Errorf("%s %s: old contents %q", c.Kind, c.Path, c.Old)
		}
	}

	// Applying replaces the symlink and leaves its target alone.
	fx.apply(symlinkSpec(), false)
	assertEqual(t, "shadow", fx.read("/etc/shadow"), "root:$6$hash\n")
	assertEqual(t, "app.conf", fx.read("/home/svc/.config/app.conf"), "from hl\n")
	if fi, err := os.Lstat(filepath.Join(fx.root, "home/svc/.config/app.conf")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("app.conf is not a regular file: %v", err)
	}
}

func TestSymlinkRemovedFileInHome(t *testing.T) {
	fx := newFixture(t)
	fx.apply(symlinkSpec(), false)

	// The user swaps its .config for a symlink before the file is removed.
	fx.write("/etc/victim/app.conf", "root only\n", 0o600)
	if err := os.RemoveAll(filepath.Join(fx.root, "home/svc/.config")); err != nil {
		t.Fatal(err)
	}
	fx.symlink(filepath.Join(fx.root, "etc/victim"), "/home/svc/.config")

	s := symlinkSpec()
	delete(s.files, "/home/svc/.config/app.conf")
	s.dirs = nil
	// Reconcile returns no report when it stops before the removals.
	rep, err := fx.reconcile(s.resolved(), s.blobs(), false)
	switch {
	case err == nil:
		t.Error("removal succeeded through a symlink leaving the home")
	case rep == nil:
		t.Errorf("apply failed before the removal: %v", err)
	case !strings.Contains(err.Error(), "escapes"):
		t.Errorf("removal failed for another reason: %v", err)
	}
	assertEqual(t, "victim", fx.read("/etc/victim/app.conf"), "root only\n")
}

func TestRootOwnedPathsApply(t *testing.T) {
	fx := newFixture(t)
	fx.apply(symlinkSpec(), false)
	assertEqual(t, "x.service", fx.read("/etc/systemd/system/x.service"), "[Service]\n")
	fx.assertMode("/etc/systemd/system/x.service", 0o644)
	fx.assertMode("/home/svc/.config/systemd", 0o755)
}

func TestSplitHome(t *testing.T) {
	for _, tc := range []struct {
		p, home, rel string
		ok           bool
	}{
		{"/home/svc/.config/app.conf", "/home/svc", ".config/app.conf", true},
		{"/home/svc", "/home/svc", ".", true},
		{"/home/svc/", "/home/svc", ".", true},
		{"/home/svc/../other/x", "/home/other", "x", true},
		{"/home", "", "", false},
		{"/homes/svc/x", "", "", false},
		{"/etc/systemd/system/x.service", "", "", false},
	} {
		home, rel, ok := splitHome(tc.p)
		if home != tc.home || rel != tc.rel || ok != tc.ok {
			t.Errorf("splitHome(%q) = %q, %q, %v; want %q, %q, %v", tc.p, home, rel, ok, tc.home, tc.rel, tc.ok)
		}
	}
}
