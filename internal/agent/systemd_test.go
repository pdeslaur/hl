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

	"github.com/pdeslaur/home-infra/hl/internal/agent/systemd"
	"github.com/pdeslaur/home-infra/hl/internal/bundle"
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
	// packages holds the installed Debian packages.
	packages map[string]bool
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
	if f.fail[cmd] {
		return errors.New("exit status 1")
	}
	return nil
}

// Command fakes `podman secret inspect` and `podman secret create`, run
// through runuser -u USER -- env ... podman.
func (f *fakeSystem) Command(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	if name == "dpkg-query" {
		var out strings.Builder
		for p := range f.packages {
			fmt.Fprintf(&out, "%s\tinstalled\n", p)
		}
		out.WriteString("removed\tconfig-files\n")
		return []byte(out.String()), nil
	}
	user := args[1]
	i := slices.Index(args, "podman")
	switch sub := args[i+1:]; {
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
	fx.agent.Drivers[bundle.Systemd] = systemd.Driver{Exec: sys.Run}
	return fx, sys
}

// svcSpec is a service user with a user unit file and a system unit file.
func svcSpec() (*bundle.Resolved, *blobs) { return namedSvcSpec("svc") }

func namedSvcSpec(name string) (*bundle.Resolved, *blobs) {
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
	res := &bundle.Resolved{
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
		res.Files = append(res.Files, bundle.ResolvedFile{
			Path: f.path, Owner: f.owner, Mode: 0o644, Unit: f.unit, Reloads: f.reloads,
			SHA256: sum(f.data), Size: int64(len(f.data)),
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
	if dry.Changes[0].Path != "user svc" || dry.Changes[0].Kind != bundle.Create {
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
		"systemctl enable network-svc.service",
		"systemctl restart network-svc.service",
		"systemctl --user -M svc@.host restart svc-pod.service",
		"systemctl enable svc-netns-bind.service",
		"systemctl start svc-netns-bind.service",
	})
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
		"systemctl enable network-svc.service",
		"systemctl start network-svc.service",
		"systemctl --user -M svc@.host start svc-pod.service",
		"systemctl enable svc-netns-bind.service",
		"systemctl start svc-netns-bind.service",
	})

	// A quadlet change reloads only the user manager and restarts the pod.
	res, _ = svcSpec()
	res.Files[1].SHA256, res.Files[1].Size = sum("[Container]\nImage=x\n"), 20
	changed := &blobs{entries: [][2]string{{sum("[Container]\nImage=x\n"), "[Container]\nImage=x\n"}}}
	if _, err := fx.reconcile(res, changed, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "commands after a quadlet change", sys.take(), []string{
		"systemctl --user -M svc@.host daemon-reload",
		"systemctl enable network-svc.service",
		"systemctl start network-svc.service",
		"systemctl --user -M svc@.host restart svc-pod.service",
		"systemctl enable svc-netns-bind.service",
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
		"systemctl stop network-svc.service",
		"systemctl stop svc-netns-bind.service",
		"systemctl daemon-reload",
	}
	for i, w := range want {
		if i >= len(cmds) || cmds[i] != w {
			t.Fatalf("commands = %q, want them to start with %q", cmds, want)
		}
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
func withSecret(res *bundle.Resolved, b *blobs, value string) {
	res.Secrets = []bundle.ResolvedSecret{{
		User: "svc", Name: "svc-oidc", Unit: "svc-pod.service", SHA256: sum(value), Size: int64(len(value)),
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
	if !slices.Contains(rep.Actions, bundle.Action{Unit: "svc-pod.service", Verb: "start"}) {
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
	if !slices.Contains(rep.Actions, bundle.Action{Unit: "svc-pod.service", Verb: "restart"}) {
		t.Errorf("actions = %v, want the pod restarted", rep.Actions)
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
		res.Files = append(res.Files, bundle.ResolvedFile{
			Path: p, Owner: owner, Mode: 0o644, Unit: "svc-pod.service",
			Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/svc"},
			SHA256:  sum(profile), Size: int64(len(profile)),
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
