package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent/systemd"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/gpu/udev"
)

// fakeSystem records commands and knows a fixed set of users. Units of
// different services run concurrently, so it's safe for concurrent use.
type fakeSystem struct {
	root  string
	users map[string][2]int
	cmds  []string
	fail  map[string]bool // commands that fail
	// secrets maps "user/name" to the hash label of podman secrets.
	secrets map[string]string
	// values maps "user/name" to the values podman secrets were created with.
	values map[string]string
	// packages holds the installed packages.
	packages map[string]bool
	// versions holds what an installed package's program prints for
	// --version.
	versions map[string]string
	// states maps units to the ActiveState systemctl show reports for them:
	// "active" unless set.
	states map[string]string
	// running, when set, is called with each command before it's recorded,
	// outside the lock, as a command would run.
	running func(cmd string)
	mu      sync.Mutex
}

func (f *fakeSystem) LookupUser(name string) (int, int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids, ok := f.users[name]
	return ids[0], ids[1], ok, nil
}

func (f *fakeSystem) Run(_ context.Context, name string, args ...string) error {
	cmd := strings.Join(append([]string{name}, args...), " ")
	if f.running != nil {
		f.running(cmd)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	if strings.HasPrefix(cmd, "loginctl enable-linger ") {
		dir := filepath.Join(f.root, lingerDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, args[1]), nil, 0o644); err != nil {
			return err
		}
	}
	if i := slices.Index(args, "install"); name == "env" && i >= 0 {
		for _, p := range args[i+2:] {
			f.packages[p] = true
		}
	}
	if strings.HasPrefix(cmd, "useradd") {
		f.users[args[len(args)-1]] = [2]int{os.Getuid(), os.Getgid()}
	}
	if name == "userdel" && !f.fail[cmd] {
		delete(f.users, args[len(args)-1])
	}
	if f.fail[cmd] {
		return errors.New("exit status 1")
	}
	return nil
}

func (f *fakeSystem) Query(ctx context.Context, name string, args ...string) ([]byte, error) {
	return f.Command(ctx, nil, name, args...)
}

// Command fakes `podman secret` ls, rm, inspect and create, run
// through runuser -u USER -- env ... podman.
func (f *fakeSystem) Command(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	if len(args) == 1 && args[0] == "--version" {
		if !f.packages[name] || f.versions[name] == "" {
			return nil, errors.New("executable file not found")
		}
		return []byte(name + " version " + f.versions[name] + "\n"), nil
	}
	if slices.Contains(args, userGenerator) {
		if f.fail[cmd] {
			return nil, errors.New("converting \"svc-app.container\": unsupported key 'ShmSize'")
		}
		return nil, nil
	}
	if name == "dpkg-query" {
		var out strings.Builder
		for p := range f.packages {
			fmt.Fprintf(&out, "%s\tinstalled\n", p)
		}
		out.WriteString("removed\tconfig-files\n")
		return []byte(out.String()), nil
	}
	if name == "rpm" {
		var out strings.Builder
		for p := range f.packages {
			fmt.Fprintln(&out, p)
		}
		return []byte(out.String()), nil
	}
	user := args[1]
	i := slices.Index(args, "podman")
	switch sub := args[i+1:]; {
	case len(sub) >= 2 && sub[0] == "secret" && sub[1] == "ls":
		var out strings.Builder
		for key := range f.secrets {
			if u, name, _ := strings.Cut(key, "/"); u == user {
				fmt.Fprintln(&out, name)
			}
		}
		return []byte(out.String()), nil
	case len(sub) == 3 && sub[0] == "secret" && sub[1] == "rm":
		if _, ok := f.secrets[user+"/"+sub[2]]; !ok || f.fail[cmd] {
			return nil, errors.New("no such secret")
		}
		delete(f.secrets, user+"/"+sub[2])
		return nil, nil
	case len(sub) >= 3 && sub[0] == "secret" && sub[1] == "inspect":
		label, ok := f.secrets[user+"/"+sub[2]]
		if !ok {
			return nil, errors.New("no such secret")
		}
		return []byte(label + "\n"), nil
	case len(sub) >= 2 && sub[0] == "secret" && sub[1] == "create":
		secret := sub[len(sub)-2]
		label := strings.TrimPrefix(sub[slices.Index(sub, "--label")+1], "hash=")
		value, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}
		f.secrets[user+"/"+secret] = label
		f.values[user+"/"+secret] = string(value)
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected command %s", cmd)
}

// listSecrets is the command listing a service user's podman secrets, which
// planning runs for every lingering user.
func listSecrets(user string) string {
	return fmt.Sprintf("runuser -u %s -- env -C /home/%s XDG_RUNTIME_DIR=/run/user/%d podman secret ls --noheading --format {{.Name}}", user, user, os.Getuid())
}

func (f *fakeSystem) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cmds
	f.cmds = nil
	return c
}

func newSystemdFixture(t *testing.T) (*fixture, *fakeSystem) {
	fx := newFixture(t)
	sys := &fakeSystem{root: fx.root, users: map[string][2]int{}, fail: map[string]bool{}, secrets: map[string]string{}, values: map[string]string{}, packages: map[string]bool{}}
	fx.agent.System = sys
	fx.agent.Drivers[bundle.Systemd] = systemd.Driver{Exec: sys.Run, Output: sys.systemctl, LookupUser: sys.LookupUser}
	return fx, sys
}

// svcSpec is a service user with a user unit file and a system unit file.
func svcSpec() (*wire.Resolved, *blobs) { return namedSvcSpec("svc") }

func namedSvcSpec(name string) (*wire.Resolved, *blobs) {
	user := bundle.Manager{Init: bundle.Systemd, User: name}
	system := bundle.Manager{Init: bundle.Systemd}
	owner := name + ":" + name
	files := []struct {
		path, data string
		unit       string
		reloads    *bundle.Manager
		owner      string
	}{
		{"/home/" + name + "/.config/containers/systemd/" + name + ".pod", "[Pod]\n", name + "-pod.service", &user, owner},
		{"/home/" + name + "/.config/containers/systemd/" + name + "-app.container", "[Container]\n", name + "-pod.service", &user, owner},
		{"/etc/systemd/system/network-" + name + ".service", "[Service]\n", "network-" + name + ".service", &system, fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())},
	}
	res := &wire.Resolved{
		Host:  "test",
		Scope: name,
		Users: []bundle.User{{Name: name, UID: os.Getuid(), GID: os.Getgid(), Home: "/home/" + name, Shell: "/bin/bash", Linger: true}},
		Units: []bundle.Unit{
			{Manager: system, Name: "network-" + name + ".service", OnChange: bundle.Restart, Enable: true},
			{Manager: user, Name: name + "-pod.service", OnChange: bundle.Restart},
			{Manager: system, Name: name + "-netns-bind.service", OnChange: bundle.Start, Enable: true, IgnoreFailure: true},
		},
	}
	b := &blobs{}
	for _, f := range files {
		res.Files = append(res.Files, wire.ResolvedFile{
			Path: f.path, Owner: f.owner, Mode: 0o644, Unit: f.unit, Reloads: f.reloads,
			SHA256: sum(f.data),
		})
		b.entries = append(b.entries, [2]string{sum(f.data), f.data})
	}
	return res, b
}

func TestServiceFirstApply(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	sys.fail["systemctl start svc-netns-bind.service"] = true

	dry, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Changes[0].Path != "user svc" || dry.Changes[0].Kind != wire.Create {
		t.Errorf("first change = %+v, want the user's creation", dry.Changes[0])
	}
	if cmds := sys.take(); len(cmds) != 0 {
		t.Errorf("dry run ran %q", cmds)
	}

	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatalf("apply failed despite IgnoreFailure: %v", err)
	}
	uid, gid := os.Getuid(), os.Getgid()
	assertEqual(t, "commands", sys.take(), []string{
		fmt.Sprintf("groupadd -f -g %d svc", gid),
		fmt.Sprintf("useradd -u %d -g %d -d /home/svc -m -s /bin/bash svc", uid, gid),
		"loginctl enable-linger svc",
		fmt.Sprintf("systemctl is-active --quiet user@%d.service", uid),
		"systemctl daemon-reload",
		"systemctl --user -M svc@.host daemon-reload",
		"systemctl enable --no-reload network-svc.service",
		"systemctl restart network-svc.service",
		"systemctl --user -M svc@.host restart svc-pod.service",
		"systemctl enable --no-reload svc-netns-bind.service",
		"systemctl start svc-netns-bind.service",
	})
}

// A bundle's user may own a path along with root, as in root:<user>, before
// it exists: an apply is planned before it creates users.
func TestOwnerLookupBundleUsers(t *testing.T) {
	lookup := ownerLookup([]bundle.User{{Name: "hl-new", UID: 1992, GID: 1993}})
	for owner, want := range map[string][2]int{
		"hl-new:hl-new": {1992, 1993},
		"root:hl-new":   {0, 1993},
		"hl-new:root":   {1992, 0},
	} {
		uid, gid, err := lookup(owner)
		if err != nil || [2]int{uid, gid} != want {
			t.Errorf("%s = %d:%d, %v, want %d:%d", owner, uid, gid, err, want[0], want[1])
		}
	}
	for _, owner := range []string{"hl-new", "root:hl-missing"} {
		if _, _, err := lookup(owner); err == nil {
			t.Errorf("%s resolved, want an error", owner)
		}
	}
}

// A unit that fails to start fails the apply, which still reports its changes.
// The manifest lists the bundle's files before the unit starts.
func TestFailedUnitFailsApply(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	restart := "systemctl --user -M svc@.host restart svc-pod.service"
	sys.fail[restart] = true
	var atRestart *wire.Manifest
	sys.running = func(cmd string) {
		if cmd != restart {
			return
		}
		var err error
		if atRestart, err = fx.agent.Manifest(); err != nil {
			t.Error(err)
		}
	}

	rep, err := fx.reconcile(res, b, false)
	if err == nil || !strings.Contains(err.Error(), "svc-pod.service") {
		t.Errorf("err = %v, want svc-pod.service's failure", err)
	}
	if rep == nil {
		t.Fatal("the failed apply returned no report")
	}
	if atRestart == nil {
		t.Fatal("no manifest when svc-pod.service restarted")
	}
	reported := changes(rep)
	for _, f := range res.Files {
		if !slices.Contains(reported, "create "+f.Path) {
			t.Errorf("reported changes = %q, want %s's creation", reported, f.Path)
		}
		if _, ok := atRestart.Files[f.Path]; !ok {
			t.Errorf("the manifest didn't list %s when svc-pod.service restarted", f.Path)
		}
	}

	dry, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Changes) != 0 {
		t.Errorf("changes after the failed apply = %q, want none", changes(dry))
	}
}

func TestServiceNoopThenChange(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.take()

	res, b = svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands without changes", sys.take(), []string{
		listSecrets("svc"),
		"systemctl enable --no-reload network-svc.service",
		"systemctl start network-svc.service",
		"systemctl --user -M svc@.host start svc-pod.service",
		"systemctl enable --no-reload svc-netns-bind.service",
		"systemctl start svc-netns-bind.service",
	})

	// A quadlet change reloads only the user manager and restarts the pod.
	res, _ = svcSpec()
	res.Files[1].SHA256 = sum("[Container]\nImage=x\n")
	changed := &blobs{entries: [][2]string{{sum("[Container]\nImage=x\n"), "[Container]\nImage=x\n"}}}
	if _, err := fx.reconcile(res, changed, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands after a quadlet change", sys.take(), []string{
		listSecrets("svc"),
		"systemctl --user -M svc@.host daemon-reload",
		"systemctl enable --no-reload network-svc.service",
		"systemctl start network-svc.service",
		"systemctl --user -M svc@.host restart svc-pod.service",
		"systemctl enable --no-reload svc-netns-bind.service",
		"systemctl start svc-netns-bind.service",
	})
}

func TestRemovedUnitFileReloads(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.take()

	res, b = svcSpec()
	res.Files = res.Files[:2] // drop network-svc.service
	res.Units = res.Units[1:2]
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	want := []string{
		listSecrets("svc"),
		"systemctl stop network-svc.service",
		"systemctl disable --no-reload network-svc.service",
		"systemctl stop svc-netns-bind.service",
		"systemctl disable --no-reload svc-netns-bind.service",
		"systemctl daemon-reload",
	}
	for i, w := range want {
		if i >= len(cmds) || cmds[i] != w {
			t.Fatalf("commands = %q, want them to start with %q", cmds, want)
		}
	}
}

func TestEmptyBundleRemovesScope(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	other, ob := namedSvcSpec("other")
	if _, err := fx.reconcile(other, ob, false); err != nil {
		t.Fatal(err)
	}
	sys.take()

	empty := &wire.Resolved{Host: "test", Scope: "svc"}
	dry, err := fx.reconcile(empty, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "planned changes", changes(dry), []string{
		"remove /etc/systemd/system/network-svc.service",
		"remove /home/svc/.config/containers/systemd/svc-app.container",
		"remove /home/svc/.config/containers/systemd/svc.pod",
	})
	assertEqual(t, "planned actions", dry.Actions, []wire.Action{
		{Unit: "network-svc.service", Verb: "stop"},
		{Unit: "network-svc.service", Verb: "disable"},
		{Unit: "svc-pod.service", Verb: "stop"},
		{Unit: "svc-netns-bind.service", Verb: "stop"},
		{Unit: "svc-netns-bind.service", Verb: "disable"},
	})
	if cmds := sys.take(); len(cmds) != 0 {
		t.Errorf("dry run ran %q", cmds)
	}

	if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands", sys.take(), []string{
		"systemctl stop network-svc.service",
		"systemctl disable --no-reload network-svc.service",
		"systemctl --user -M svc@.host stop svc-pod.service",
		"systemctl stop svc-netns-bind.service",
		"systemctl disable --no-reload svc-netns-bind.service",
		"systemctl daemon-reload",
		"systemctl --user -M svc@.host daemon-reload",
	})
	for _, f := range res.Files {
		if _, err := os.Stat(filepath.Join(fx.root, f.Path)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", f.Path, err)
		}
	}

	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Scopes["svc"]; ok {
		t.Error("the manifest still records svc's scope")
	}
	if _, ok := m.Scopes["other"]; !ok {
		t.Error("the manifest lost the other service's scope")
	}
	for p, f := range m.Files {
		if f.Scope == "svc" {
			t.Errorf("the manifest still lists %s", p)
		}
	}
	for _, u := range m.Units {
		if u.Scope == "svc" {
			t.Errorf("the manifest still lists %s", u.Name)
		}
	}
}

func TestEmptyBundleRemovesUser(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.users["svc"] = [2]int{2023, 2023}
	sys.take()

	empty := &wire.Resolved{Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}
	dry, err := fx.reconcile(empty, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := changes(dry); got[len(got)-1] != "remove user svc (uid 2023, with its home)" {
		t.Errorf("planned changes = %q, want the user's removal last", got)
	}
	if cmds := sys.take(); len(cmds) != 0 {
		t.Errorf("dry run ran %q", cmds)
	}

	if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	want := []string{
		"systemctl --user -M svc@.host daemon-reload",
		"loginctl disable-linger svc",
		"systemctl stop user@2023.service",
		"userdel -r svc",
	}
	if i := slices.Index(cmds, want[0]); i < 0 || !slices.Equal(cmds[i:], want) {
		t.Errorf("commands = %q, want them to end with %q", cmds, want)
	}

	// The user is gone: removing it again changes nothing.
	rep, err := fx.reconcile(empty, &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Changes) != 0 || len(rep.Actions) != 0 {
		t.Errorf("second removal = %+v, want nothing", rep)
	}
}

func TestUserRemovalIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bundles func() []*wire.Resolved
		uid     int
	}{{
		name: "bundle isn't empty",
		bundles: func() []*wire.Resolved {
			res, _ := svcSpec()
			res.RemoveUsers = []string{"svc"}
			return []*wire.Resolved{res}
		},
		uid: 2023,
	}, {
		name: "another bundle declares the user",
		bundles: func() []*wire.Resolved {
			res, _ := svcSpec()
			res.Scope = "renamed"
			return []*wire.Resolved{res, {Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}}
		},
		uid: 2023,
	}, {
		name: "user hl didn't create",
		bundles: func() []*wire.Resolved {
			return []*wire.Resolved{{Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}}
		},
		uid: 2023,
	}, {
		name: "system user",
		bundles: func() []*wire.Resolved {
			return []*wire.Resolved{{Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}}
		},
		uid: 100,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			fx, sys := newSystemdFixture(t)
			sys.users["svc"] = [2]int{tc.uid, tc.uid}
			if _, err := fx.agent.Reconcile(context.Background(), tc.bundles(), &blobs{}, false); err == nil {
				t.Fatal("removal succeeded")
			}
			if cmds := sys.take(); slices.Contains(cmds, "userdel -r svc") {
				t.Errorf("ran %q", cmds)
			}
		})
	}
}

// A manifest written before users were recorded knows the service's user by
// its files, which the removal forgets: a failed userdel can still be retried.
func TestFailedUserRemovalOfOldManifestIsRetried(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	m.Users = nil
	if err := fx.agent.writeManifest(m); err != nil {
		t.Fatal(err)
	}
	sys.users["svc"] = [2]int{2023, 2023}
	sys.fail["userdel -r svc"] = true
	sys.take()

	empty := &wire.Resolved{Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}
	if _, err := fx.reconcile(empty, &blobs{}, false); err == nil {
		t.Fatal("removal succeeded despite userdel failing")
	}
	if m, err = fx.agent.Manifest(); err != nil {
		t.Fatal(err)
	}
	if m.Users["svc"] != "svc" {
		t.Errorf("manifest users = %v, want svc kept for a retry", m.Users)
	}

	sys.fail["userdel -r svc"] = false
	sys.take()
	if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	if cmds := sys.take(); !slices.Contains(cmds, "userdel -r svc") {
		t.Errorf("retry ran %q, want userdel", cmds)
	}
	if m, err = fx.agent.Manifest(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Users["svc"]; ok {
		t.Errorf("manifest users = %v, want svc gone", m.Users)
	}
}

func TestUserOwningAnotherScopesFileIsKept(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	// Another scope took over the service's files, owner included.
	res.Scope = "renamed"
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	sys.users["svc"] = [2]int{2023, 2023}
	sys.take()

	empty := &wire.Resolved{Host: "test", Scope: "svc", RemoveUsers: []string{"svc"}}
	if _, err := fx.reconcile(empty, &blobs{}, false); err == nil || !strings.Contains(err.Error(), "managed by renamed") {
		t.Fatalf("err = %v, want a refusal naming the other scope", err)
	}
	if cmds := sys.take(); len(cmds) != 0 {
		t.Errorf("ran %q", cmds)
	}
}

func TestUserWithOtherUID(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	sys.users["svc"] = [2]int{1234, 1234}
	res, b := svcSpec()
	_, err := fx.reconcile(res, b, false)
	if err == nil || !strings.Contains(err.Error(), "exists with uid 1234") {
		t.Fatalf("err = %v, want a uid mismatch", err)
	}
}

// withSecret adds a podman secret restarting the pod to a service bundle.
func withSecret(res *wire.Resolved, b *blobs, value string) {
	res.Secrets = []wire.ResolvedSecret{{
		User: "svc", Name: "svc-oidc", Unit: "svc-pod.service", SHA256: sum(value),
	}}
	b.entries = append(b.entries, [2]string{sum(value), value})
}

func TestPodmanSecret(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	withSecret(res, b, "s3cret")

	rep, err := fx.reconcile(res, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(changes(rep), "create podman secret svc/svc-oidc") {
		t.Errorf("changes = %v, want the secret's creation", changes(rep))
	}
	assertEqual(t, "value", sys.values["svc/svc-oidc"], "s3cret")
	sys.take()

	// Unchanged: inspected, not recreated, and the pod only started.
	res, b = svcSpec()
	withSecret(res, b, "s3cret")
	rep, err = fx.reconcile(res, b, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", changes(rep), []string(nil))
	for _, c := range sys.take() {
		if strings.Contains(c, "secret create") {
			t.Errorf("recreated an unchanged secret: %s", c)
		}
	}
	if !slices.Contains(rep.Actions, wire.Action{Unit: "svc-pod.service", Verb: "start"}) {
		t.Errorf("actions = %v, want the pod started", rep.Actions)
	}

	// Changed: replaced, and the pod restarts to read it.
	res, b = svcSpec()
	withSecret(res, b, "n3w")
	rep, err = fx.reconcile(res, b, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", changes(rep), []string{"update podman secret svc/svc-oidc"})
	assertEqual(t, "value", sys.values["svc/svc-oidc"], "n3w")
	if !slices.Contains(rep.Actions, wire.Action{Unit: "svc-pod.service", Verb: "restart"}) {
		t.Errorf("actions = %v, want the pod restarted", rep.Actions)
	}
}

// A secret hl wrote that the bundle no longer declares is removed after the
// pod restarts; one without hl's label, created by hand, is kept.
func TestPodmanSecretRemoved(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	withSecret(res, b, "s3cret")
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.secrets["svc/by-hand"] = ""
	sys.take()

	res, _ = svcSpec()
	rep, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", changes(rep), []string{"remove podman secret svc/svc-oidc"})
	if _, ok := sys.secrets["svc/svc-oidc"]; !ok {
		t.Error("a dry run removed the secret")
	}

	res, b = svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := sys.secrets["svc/svc-oidc"]; ok {
		t.Error("kept the secret the bundle no longer declares")
	}
	if _, ok := sys.secrets["svc/by-hand"]; !ok {
		t.Error("removed a secret hl didn't write")
	}
	cmds := sys.take()
	rm := slices.IndexFunc(cmds, func(c string) bool { return strings.HasSuffix(c, "podman secret rm svc-oidc") })
	start := slices.IndexFunc(cmds, func(c string) bool { return strings.Contains(c, "svc-pod.service") })
	if rm < 0 || start < 0 || rm < start {
		t.Errorf("commands = %v, want the secret removed after the pod's units run", cmds)
	}
}

// A secret created before hl managed it, labeled with its value's hash, is
// kept as is.
func TestPodmanSecretCreatedOutsideHL(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	sys.users["svc"] = [2]int{os.Getuid(), os.Getgid()}
	sys.secrets["svc/svc-oidc"] = sum("s3cret")
	withSecret(res, b, "s3cret")

	rep, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes(rep) {
		if strings.Contains(c, "podman secret") {
			t.Errorf("change %q for a current secret", c)
		}
	}
	if !strings.Contains(strings.Join(sys.take(), "\n"),
		fmt.Sprintf("runuser -u svc -- env -C /home/svc XDG_RUNTIME_DIR=/run/user/%d podman secret inspect svc-oidc --format {{.Spec.Labels.hash}}", os.Getuid())) {
		t.Error("didn't inspect the secret as its user")
	}
}

// A file's trigger runs once after it changes, before units, and not when
// the file is current.
func TestTrigger(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	profile := "/config/ rw,\n"
	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	for _, p := range []string{"/etc/apparmor.d/local/svc", "/etc/apparmor.d/local/svc2"} {
		res.Files = append(res.Files, wire.ResolvedFile{
			Path: p, Owner: owner, Mode: 0o644, Unit: "svc-pod.service",
			Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/svc"},
			SHA256:  sum(profile),
		})
	}
	b.entries = append(b.entries, [2]string{sum(profile), profile})

	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	run := slices.Index(cmds, "apparmor_parser -r /etc/apparmor.d/svc")
	pod := slices.IndexFunc(cmds, func(c string) bool { return strings.HasSuffix(c, "svc-pod.service") })
	if run < 0 || run > pod || slices.Index(cmds[run+1:], cmds[run]) >= 0 {
		t.Errorf("commands = %q, want the trigger once, before the pod", cmds)
	}

	res2, b2 := svcSpec()
	res2.Files = append(res2.Files, res.Files[3:]...)
	rep, err := fx.reconcile(res2, b2, false)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sys.take(), "apparmor_parser -r /etc/apparmor.d/svc") {
		t.Error("trigger ran for a current file")
	}
	for _, a := range rep.Actions {
		if a.Verb == "run" {
			t.Errorf("reported %v for a current file", a)
		}
	}
}

// withRules adds AppArmor rules for profile to a service, as the apparmor
// extension does.
func withRules(res *wire.Resolved, b *blobs, profile, rules string) {
	res.Files = append(res.Files, wire.ResolvedFile{
		Path: "/etc/apparmor.d/local/" + profile, Owner: owner, Mode: 0o644, Unit: "svc-pod.service",
		Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/" + profile},
		SHA256:  sum(rules),
	})
	b.entries = append(b.entries, [2]string{sum(rules), rules})
}

// newRulesFixture is a host with the profiles media and other, where svc was
// applied with rules for media.
func newRulesFixture(t *testing.T) (*fixture, *fakeSystem) {
	t.Helper()
	fx, sys := newSystemdFixture(t)
	fx.write("/etc/apparmor.d/media", "profile media {}\n", 0o644)
	fx.write("/etc/apparmor.d/other", "profile other {}\n", 0o644)
	res, b := svcSpec()
	withRules(res, b, "media", "/config/ rw,\n")
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.take()
	return fx, sys
}

const (
	mediaRules  = "/etc/apparmor.d/local/media"
	reloadMedia = "apparmor_parser -r /etc/apparmor.d/media"
	restartPod  = "systemctl --user -M svc@.host restart svc-pod.service"
)

// assertEmptied checks that media's rules are an empty file, 0644 and owned by
// the agent's user, which no manifest entry lists.
func (fx *fixture) assertEmptied() {
	fx.t.Helper()
	st, err := fx.agent.stat(mediaRules)
	if err != nil {
		fx.t.Fatal(err)
	}
	if !st.Exists || st.SHA256 != sum("") || st.Mode != 0o644 || st.uid != os.Getuid() || st.gid != os.Getgid() {
		fx.t.Errorf("%s = %+v, want it empty, 0644 and the agent's", mediaRules, st)
	}
	fx.assertMissing(mediaRules + tmpSuffix)
	m, err := fx.agent.Manifest()
	if err != nil {
		fx.t.Fatal(err)
	}
	if _, ok := m.Files[mediaRules]; ok {
		fx.t.Errorf("the manifest still lists %s", mediaRules)
	}
}

// assertOrder checks that each of want ran exactly once, in that order.
func assertOrder(t *testing.T, cmds []string, want ...string) {
	t.Helper()
	got := slices.DeleteFunc(slices.Clone(cmds), func(c string) bool { return !slices.Contains(want, c) })
	if !slices.Equal(got, want) {
		t.Errorf("commands = %q, want %q once each, in that order", cmds, want)
	}
}

func TestAppArmorRulesRemoved(t *testing.T) {
	fx, sys := newRulesFixture(t)
	// The file's mode and contents on disk don't matter.
	fx.write(mediaRules, "/edited/ rw,\n", 0o600)
	sys.running = func(cmd string) {
		if cmd == reloadMedia && fx.read(mediaRules) != "" {
			t.Error("the profile was reloaded before its rules were emptied")
		}
	}

	res, _ := svcSpec()
	dry, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "planned changes", dry.Changes, []wire.Change{{Kind: wire.Remove, Path: mediaRules, Reason: "emptied"}})
	assertEqual(t, "planned actions", dry.Actions, []wire.Action{
		{Unit: reloadMedia, Verb: "run"},
		{Unit: "network-svc.service", Verb: "start"},
		{Unit: "svc-pod.service", Verb: "restart"},
		{Unit: "svc-netns-bind.service", Verb: "start"},
	})
	assertEqual(t, "rules after the dry run", fx.read(mediaRules), "/edited/ rw,\n")
	if cmds := sys.take(); slices.Contains(cmds, reloadMedia) || slices.Contains(cmds, restartPod) {
		t.Errorf("dry run ran %q", cmds)
	}

	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), reloadMedia, restartPod)
	fx.assertEmptied()

	// Once emptied, there's nothing left to do.
	rep, err := fx.reconcile(res, &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", len(rep.Changes), 0)
	if cmds := sys.take(); slices.Contains(cmds, reloadMedia) || slices.Contains(cmds, restartPod) {
		t.Errorf("a second apply ran %q", cmds)
	}
}

func TestAppArmorRulesRemovedWithScope(t *testing.T) {
	fx, sys := newRulesFixture(t)
	if _, err := fx.reconcile(&wire.Resolved{Host: "test", Scope: "svc"}, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), "systemctl --user -M svc@.host stop svc-pod.service", reloadMedia)
	fx.assertEmptied()
}

func TestAppArmorProfileChanged(t *testing.T) {
	fx, sys := newRulesFixture(t)
	res, b := svcSpec()
	withRules(res, b, "other", "/config/ rw,\n")
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), reloadMedia, "apparmor_parser -r /etc/apparmor.d/other", restartPod)
	fx.assertEmptied()
	assertEqual(t, "the other profile's rules", fx.read("/etc/apparmor.d/local/other"), "/config/ rw,\n")
}

// Without the profile there's nothing to reload: its rules are deleted.
func TestAppArmorRulesRemovedWithoutProfile(t *testing.T) {
	fx, sys := newRulesFixture(t)
	if err := os.Remove(filepath.Join(fx.root, "/etc/apparmor.d/media")); err != nil {
		t.Fatal(err)
	}
	res, _ := svcSpec()
	rep, err := fx.reconcile(res, &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", rep.Changes, []wire.Change{{Kind: wire.Remove, Path: mediaRules}})
	if cmds := sys.take(); slices.Contains(cmds, reloadMedia) || slices.Contains(cmds, restartPod) {
		t.Errorf("commands = %q, want no reload or restart", cmds)
	}
	fx.assertMissing(mediaRules)
}

// Rules an earlier version of hl deployed are in a manifest without any trace
// of their trigger.
func TestAppArmorRulesOfOldManifestRemoved(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	fx.write("/etc/apparmor.d/media", "profile media {}\n", 0o644)
	fx.write(mediaRules, "/config/ rw,\n", 0o644)
	fx.write("/state/manifest.json", fmt.Sprintf(`{"version": 1, "files": {%q: {"sha256": %q, "owner": "root:root", "mode": "0644", "unit": "svc-pod.service", "scope": "svc"}}, "units": []}`,
		mediaRules, sum("/config/ rw,\n")), 0o600)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), reloadMedia, restartPod)
	fx.assertEmptied()
}

func TestAppArmorReloadFailureIsReported(t *testing.T) {
	fx, sys := newRulesFixture(t)
	sys.fail[reloadMedia] = true
	res, _ := svcSpec()
	if _, err := fx.reconcile(res, &blobs{}, false); err == nil {
		t.Error("a failed reload wasn't reported")
	}
	assertOrder(t, sys.take(), reloadMedia, restartPod)
	fx.assertEmptied()
}

// Rules another bundle of the exchange claims aren't removed.
func TestAppArmorRulesMoveScope(t *testing.T) {
	fx, sys := newRulesFixture(t)
	res, b := svcSpec()
	host := &wire.Resolved{Host: "test", Scope: wire.ScopeHost}
	withRules(host, b, "media", "/config/ rw,\n")
	if _, err := fx.agent.Reconcile(t.Context(), []*wire.Resolved{host, res}, b, false); err != nil {
		t.Fatal(err)
	}
	if cmds := sys.take(); slices.Contains(cmds, reloadMedia) || slices.Contains(cmds, restartPod) {
		t.Errorf("commands = %q, want no reload or restart", cmds)
	}
	assertEqual(t, "rules", fx.read(mediaRules), "/config/ rw,\n")
}

const reloadRender = "sh -c udevadm control --reload && udevadm trigger --subsystem-match=drm --action=change"

// newRenderFixture is a host with gpu.udev's rule in a manifest as an earlier
// version of hl wrote it.
func newRenderFixture(t *testing.T) (*fixture, *fakeSystem) {
	t.Helper()
	fx, sys := newSystemdFixture(t)
	const data = "SUBSYSTEM==\"drm\"\n"
	fx.write(renderRule, data, 0o644)
	fx.write("/state/manifest.json", fmt.Sprintf(`{"version": 1, "files": {%q: {"sha256": %q, "owner": %q, "mode": "0644", "scope": "host"}}, "units": []}`,
		renderRule, sum(data), owner), 0o600)
	return fx, sys
}

// The agent can't import the module, so it has its own copy of the rule's path
// and trigger.
func TestRenderRuleMatchesModule(t *testing.T) {
	b := &bundle.Bundle{}
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd}}
	if err := new(udev.Udev).Render(host, modules.NewBuilder(b, "gpu", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 1 {
		t.Fatalf("gpu.udev renders %d files, want 1", len(b.Files))
	}
	assertEqual(t, "path", renderRule, b.Files[0].Path)
	assertEqual(t, "reload", renderReload, b.Files[0].Trigger)
}

func TestRenderRuleRemoved(t *testing.T) {
	fx, sys := newRenderFixture(t)
	sys.running = func(cmd string) {
		if cmd == reloadRender {
			fx.assertMissing(renderRule)
		}
	}
	res := &wire.Resolved{Host: "test", Scope: wire.ScopeHost}

	dry, err := fx.reconcile(res, &blobs{}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "planned changes", dry.Changes, []wire.Change{{Kind: wire.Remove, Path: renderRule}})
	assertEqual(t, "planned actions", dry.Actions, []wire.Action{{Unit: reloadRender, Verb: "run"}})
	assertEqual(t, "commands of the dry run", len(sys.take()), 0)
	if st, err := fx.agent.stat(renderRule); err != nil || !st.Exists {
		t.Errorf("rule after the dry run = %+v, %v, want it kept", st, err)
	}

	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), reloadRender)
	fx.assertMissing(renderRule)

	// Once removed, there's nothing left to do.
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands of a second apply", len(sys.take()), 0)
}

// A rule deleted by hand may not have been followed by a reload.
func TestMissingRenderRuleReloads(t *testing.T) {
	fx, sys := newRenderFixture(t)
	if err := os.Remove(filepath.Join(fx.root, renderRule)); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.reconcile(&wire.Resolved{Host: "test", Scope: wire.ScopeHost}, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), reloadRender)
}

func TestRenderReloadFailureIsReported(t *testing.T) {
	fx, sys := newRenderFixture(t)
	sys.fail[reloadRender] = true
	if _, err := fx.reconcile(&wire.Resolved{Host: "test", Scope: wire.ScopeHost}, &blobs{}, false); err == nil {
		t.Error("a failed reload wasn't reported")
	}
	assertOrder(t, sys.take(), reloadRender)
	fx.assertMissing(renderRule)
}

// A rule another bundle of the exchange claims isn't removed.
func TestRenderRuleMovesScope(t *testing.T) {
	fx, sys := newRenderFixture(t)
	res, b := svcSpec()
	data := fx.read(renderRule)
	res.Files = append(res.Files, wire.ResolvedFile{
		Path: renderRule, Owner: owner, Mode: 0o644, Trigger: renderReload, SHA256: sum(data),
	})
	host := &wire.Resolved{Host: "test", Scope: wire.ScopeHost}
	if _, err := fx.agent.Reconcile(t.Context(), []*wire.Resolved{host, res}, b, false); err != nil {
		t.Fatal(err)
	}
	if cmds := sys.take(); slices.Contains(cmds, reloadRender) {
		t.Errorf("commands = %q, want no reload", cmds)
	}
	assertEqual(t, "rule", fx.read(renderRule), data)
}

// Other files' triggers name the file, so they'd fail once it's removed.
func TestRemovedFileDoesNotTrigger(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	const conf, data = "/etc/sysctl.d/svc.conf", "net.ipv4.ip_forward = 1\n"
	res.Files = append(res.Files, wire.ResolvedFile{
		Path: conf, Owner: owner, Mode: 0o644, Unit: "svc-pod.service",
		Trigger: []string{"sysctl", "-p", conf}, SHA256: sum(data),
	})
	b.entries = append(b.entries, [2]string{sum(data), data})
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	sys.take()

	res, _ = svcSpec()
	if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	if cmds := sys.take(); slices.Contains(cmds, "sysctl -p "+conf) || slices.Contains(cmds, restartPod) {
		t.Errorf("commands = %q, want no trigger or restart", cmds)
	}
	fx.assertMissing(conf)
}

// systemctl answers the queries the systemd driver's Status makes, unrecorded:
// no failed units it wasn't asked about, and each unit shown in states.
func (f *fakeSystem) systemctl(_ context.Context, _ string, args ...string) ([]byte, error) {
	i := slices.Index(args, "--")
	if !slices.Contains(args, "show") || i < 0 {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var blocks []string
	for _, u := range args[i+1:] {
		state := f.states[u]
		if state == "" {
			state = "active"
		}
		blocks = append(blocks, "Id="+u+"\nActiveState="+state+"\nSubState=running")
	}
	return []byte(strings.Join(blocks, "\n\n") + "\n"), nil
}

// A dry run gives the start of a failed unit a reason, so a plan changing
// nothing else still applies, starting it; running units' starts have none.
func TestPlanStartsFailedUnits(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	res, b := svcSpec()
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}

	reasons := func() map[string]string {
		t.Helper()
		rep, err := fx.reconcile(res, &blobs{}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Changes) != 0 {
			t.Fatalf("changes = %q, want none", changes(rep))
		}
		got := map[string]string{}
		for _, a := range rep.Actions {
			if a.Verb == "start" {
				got[a.Unit] = a.Reason
			}
		}
		return got
	}
	for unit, reason := range reasons() {
		if reason != "" {
			t.Errorf("%s: reason %q with every unit running, want none", unit, reason)
		}
	}

	sys.states = map[string]string{"network-svc.service": "failed"}
	got := reasons()
	if got["network-svc.service"] != "failed" {
		t.Errorf("network-svc.service: reason %q, want failed", got["network-svc.service"])
	}
	for unit, reason := range got {
		if unit != "network-svc.service" && reason != "" {
			t.Errorf("%s: reason %q, want none", unit, reason)
		}
	}
}
