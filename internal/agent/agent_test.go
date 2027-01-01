package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent/initd"
	"github.com/pdeslaur/hl/internal/wire"
)

var owner = fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// fixture is a host under a temp dir with two init scripts that log their
// invocations.
type fixture struct {
	t     *testing.T
	root  string
	agent *Agent
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	fx := &fixture{t: t, root: root, agent: &Agent{
		Root:     root,
		StateDir: "/state",
		Drivers:  map[bundle.Init]Driver{bundle.InitD: initd.Driver{Root: root}},
		SHA256:   "agent-sha",
	}}
	return fx
}

// installScript writes an init script that appends "<name> <verb>" to a log.
func (fx *fixture) script(name string) string {
	return fmt.Sprintf("#!/bin/sh\necho \"%s $1\" >> %s/units.log\n", name, fx.root)
}

func (fx *fixture) units() []string {
	b, err := os.ReadFile(filepath.Join(fx.root, "units.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		fx.t.Fatal(err)
	}
	os.Remove(filepath.Join(fx.root, "units.log"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (fx *fixture) read(p string) string {
	fx.t.Helper()
	b, err := os.ReadFile(filepath.Join(fx.root, p))
	if err != nil {
		fx.t.Fatal(err)
	}
	return string(b)
}

func (fx *fixture) write(p, data string, mode os.FileMode) {
	fx.t.Helper()
	full := filepath.Join(fx.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		fx.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(data), mode); err != nil {
		fx.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		fx.t.Fatal(err)
	}
}

// spec is a bundle in test form: path → contents.
type spec struct {
	files map[string]file
	units []bundle.Unit
	dirs  []bundle.Dir
	scope string
}

type file struct {
	data      string
	mode      bundle.Mode
	unit      string
	sensitive bool
	redacted  string
}

func (fx *fixture) baseSpec() spec {
	return spec{
		dirs: []bundle.Dir{{Path: "/data/bin", Owner: owner, Mode: 0o700}},
		files: map[string]file{
			"/data/bin/tool":          {data: "tool v1", mode: 0o755, unit: "S99tool"},
			"/data/tool.env":          {data: "PASSWORD=secret\n", mode: 0o600, unit: "S99tool", sensitive: true},
			"/data/tool.conf":         {data: "a=1\n", mode: 0o644, unit: "S99tool"},
			"/etc/init.d/S99tool":     {data: fx.script("S99tool"), mode: 0o755, unit: "S99tool"},
			"/etc/init.d/S15firewall": {data: fx.script("S15firewall"), mode: 0o755, unit: "S15firewall"},
		},
		units: []bundle.Unit{
			{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S99tool", OnChange: bundle.Restart},
			{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S15firewall", OnChange: bundle.Start},
		},
	}
}

func (s spec) resolved() *wire.Resolved {
	scope := s.scope
	if scope == "" {
		scope = wire.ScopeHost
	}
	r := &wire.Resolved{Host: "test", Scope: scope, Dirs: s.dirs, Units: s.units}
	paths := make([]string, 0, len(s.files))
	for p := range s.files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		f := s.files[p]
		r.Files = append(r.Files, wire.ResolvedFile{
			Path: p, Owner: owner, Mode: f.mode, Unit: f.unit,
			SHA256: sum(f.data), Sensitive: f.sensitive, Redacted: f.redacted,
		})
	}
	return r
}

type blobs struct {
	entries [][2]string // sha, data
}

func (b *blobs) Next() (string, io.Reader, error) {
	if len(b.entries) == 0 {
		return "", nil, io.EOF
	}
	e := b.entries[0]
	b.entries = b.entries[1:]
	return e[0], strings.NewReader(e[1]), nil
}

func (s spec) blobs() *blobs {
	b := &blobs{}
	for _, f := range s.files {
		b.entries = append(b.entries, [2]string{sum(f.data), f.data})
	}
	return b
}

// reconcile applies one bundle.
func (fx *fixture) reconcile(res *wire.Resolved, b Blobs, dryRun bool) (*wire.Report, error) {
	reps, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{res}, b, dryRun)
	if len(reps) == 0 {
		return nil, err
	}
	return reps[0], err
}

func (fx *fixture) apply(s spec, dryRun bool) *wire.Report {
	fx.t.Helper()
	rep, err := fx.reconcile(s.resolved(), s.blobs(), dryRun)
	if err != nil {
		fx.t.Fatal(err)
	}
	return rep
}

func changes(r *wire.Report) []string {
	var out []string
	for _, c := range r.Changes {
		s := string(c.Kind) + " " + c.Path
		if c.Reason != "" {
			s += " (" + c.Reason + ")"
		}
		out = append(out, s)
	}
	return out
}

func assertEqual[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

func TestFirstApplyThenNoop(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()

	rep := fx.apply(s, false)
	assertEqual(t, "changes", changes(rep), []string{
		"create /data/bin (directory)",
		"create /data/bin/tool",
		"create /data/tool.conf",
		"create /data/tool.env",
		"create /etc/init.d/S15firewall",
		"create /etc/init.d/S99tool",
	})
	assertEqual(t, "units", fx.units(), []string{"S99tool restart", "S15firewall start"})
	assertEqual(t, "tool", fx.read("/data/bin/tool"), "tool v1")
	fi, err := os.Stat(filepath.Join(fx.root, "/data/bin"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "dir mode", fi.Mode().Perm(), os.FileMode(0o700))
	fi, err = os.Stat(filepath.Join(fx.root, "/data/tool.env"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "env mode", fi.Mode().Perm(), os.FileMode(0o600))

	rep = fx.apply(s, false)
	assertEqual(t, "changes on second apply", changes(rep), []string(nil))
	assertEqual(t, "units on second apply", fx.units(), []string{"S99tool start", "S15firewall start"})
}

func TestDryRunWritesNothing(t *testing.T) {
	fx := newFixture(t)
	rep := fx.apply(fx.baseSpec(), true)
	if !rep.DryRun || len(rep.Changes) != 6 {
		t.Errorf("report = %+v, want a dry run with 6 changes", rep)
	}
	assertEqual(t, "units", fx.units(), []string(nil))
	if _, err := os.Stat(filepath.Join(fx.root, "data")); !os.IsNotExist(err) {
		t.Errorf("dry run created /data: %v", err)
	}
	m, err := fx.agent.Manifest()
	if err != nil || m != nil {
		t.Errorf("manifest = %v, %v; want none", m, err)
	}
}

func TestAdoptExistingFiles(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	if err := os.MkdirAll(filepath.Join(fx.root, "/data/bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for p, f := range s.files {
		fx.write(p, f.data, f.mode.Perm())
	}

	rep := fx.apply(s, false)
	for _, c := range rep.Changes {
		if c.Kind != wire.Adopt {
			t.Errorf("change %+v, want only adopts", c)
		}
	}
	assertEqual(t, "units", fx.units(), []string{"S99tool start", "S15firewall start"})
	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "manifest files", len(m.Files), len(s.files))

	rep = fx.apply(s, false)
	assertEqual(t, "changes after adopting", changes(rep), []string(nil))
}

func TestRecordChangedEntry(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	fx.apply(s, false)
	fx.units()

	s.files["/data/tool.conf"] = file{data: "a=1\n", mode: 0o644, unit: "S15firewall"}
	rep := fx.apply(s, false)
	assertEqual(t, "changes", changes(rep), []string{"record /data/tool.conf"})
	assertEqual(t, "units", fx.units(), []string{"S99tool start", "S15firewall start"})

	rep = fx.apply(s, false)
	assertEqual(t, "changes after recording", changes(rep), []string(nil))
}

func TestDriftAndRestore(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	fx.apply(s, false)
	fx.units()

	fx.write("/data/tool.conf", "a=2\n", 0o644)
	fx.write("/data/tool.env", "PASSWORD=edited\n", 0o600)
	if err := os.Remove(filepath.Join(fx.root, "/etc/init.d/S15firewall")); err != nil {
		t.Fatal(err)
	}

	rep := fx.apply(s, true)
	assertEqual(t, "changes", changes(rep), []string{
		"update /data/tool.conf (content, modified on host)",
		"update /data/tool.env (content, modified on host)",
		"restore /etc/init.d/S15firewall (missing)",
	})
	for _, c := range rep.Changes {
		switch c.Path {
		case "/data/tool.conf":
			assertEqual(t, "old tool.conf", string(c.Old), "a=2\n")
		case "/data/tool.env":
			if c.Old != nil {
				t.Errorf("old contents of a sensitive file were returned: %q", c.Old)
			}
		}
	}
	assertEqual(t, "actions", rep.Actions, []wire.Action{{Unit: "S99tool", Verb: "restart"}, {Unit: "S15firewall", Verb: "start"}})

	fx.apply(s, false)
	assertEqual(t, "units", fx.units(), []string{"S99tool restart", "S15firewall start"})
	assertEqual(t, "tool.conf", fx.read("/data/tool.conf"), "a=1\n")
	assertEqual(t, "S15firewall", fx.read("/etc/init.d/S15firewall"), fx.script("S15firewall"))
}

// TestRemovedSecretStaysHidden checks that a plan never returns a secret that
// the new version of its file no longer has.
func TestRemovedSecretStaysHidden(t *testing.T) {
	const path = "/etc/report.env"
	one := func(f file) spec {
		f.mode = 0o600
		return spec{files: map[string]file{path: f}}
	}
	secret := one(file{data: "URL=x\nTOKEN=hunter2\n", sensitive: true, redacted: "URL=x\nTOKEN=REDACTED\n"})
	literal := one(file{data: "URL=x\nTOKEN=hunter2\n"})
	partly := one(file{data: "URL=x\nTOKEN=hunter2\n", sensitive: true, redacted: "URL=REDACTED\nTOKEN=hunter2\n"})
	without := one(file{data: "URL=x\n"})

	for _, tc := range []struct {
		name    string
		applied []spec
		edited  string // contents written on the host after the applies
		want    []byte
	}{
		{"untouched", []spec{secret}, "", []byte("URL=x\nTOKEN=REDACTED\n")},
		{"modified on host", []spec{secret}, "URL=y\nTOKEN=hunter2\n", nil},
		{"literal made secret", []spec{literal, secret}, "", []byte("URL=x\nTOKEN=REDACTED\n")},
		{"another literal made secret", []spec{partly, secret}, "", []byte("URL=x\nTOKEN=REDACTED\n")},
		{"never secret", []spec{literal}, "", []byte("URL=x\nTOKEN=hunter2\n")},
		{"never secret, modified on host", []spec{literal}, "URL=y\n", []byte("URL=y\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			for i, s := range tc.applied {
				rep := fx.apply(s, false)
				if i > 0 {
					assertEqual(t, "changes", changes(rep), []string{"record " + path})
					assertEqual(t, "changes after recording", changes(fx.apply(s, true)), []string(nil))
				}
			}
			reason := "content"
			if tc.edited != "" {
				fx.write(path, tc.edited, 0o600)
				reason = "content, modified on host"
			}

			rep := fx.apply(without, true)
			assertEqual(t, "changes", changes(rep), []string{"update " + path + " (" + reason + ")"})
			assertEqual(t, "old contents", rep.Changes[0].Old, tc.want)
		})
	}
}

func TestModeOnlyChangeNeedsNoBlob(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	fx.apply(s, false)
	fx.units()
	if err := os.Chmod(filepath.Join(fx.root, "/data/tool.conf"), 0o666); err != nil {
		t.Fatal(err)
	}

	rep, err := fx.reconcile(s.resolved(), &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "changes", changes(rep), []string{"update /data/tool.conf (mode 0666 → 0644)"})
	fi, err := os.Stat(filepath.Join(fx.root, "/data/tool.conf"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "mode", fi.Mode().Perm(), os.FileMode(0o644))
	assertEqual(t, "units", fx.units(), []string{"S99tool restart", "S15firewall start"})
}

func TestRemovalsStayInScope(t *testing.T) {
	fx := newFixture(t)
	host := fx.baseSpec()
	fx.apply(host, false)

	svc := spec{scope: "svc", files: map[string]file{"/svc/app.conf": {data: "x", mode: 0o644}}}
	fx.apply(svc, false)
	fx.units()

	// The host layer drops S99tool and its files.
	smaller := fx.baseSpec()
	for p, f := range smaller.files {
		if f.unit == "S99tool" && p != "/etc/init.d/S99tool" {
			delete(smaller.files, p)
		}
	}
	delete(smaller.files, "/etc/init.d/S99tool")
	smaller.units = smaller.units[1:]

	rep := fx.apply(smaller, false)
	assertEqual(t, "changes", changes(rep), []string{
		"remove /data/bin/tool",
		"remove /data/tool.conf",
		"remove /data/tool.env",
		"remove /etc/init.d/S99tool",
	})
	assertEqual(t, "units", fx.units(), []string{"S99tool stop", "S15firewall start"})
	if _, err := os.Stat(filepath.Join(fx.root, "/svc/app.conf")); err != nil {
		t.Errorf("file of another scope was removed: %v", err)
	}
	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Files["/svc/app.conf"]; !ok {
		t.Error("manifest lost the other scope's file")
	}
}

// TestRemovedFileKeepsDir checks that a directory leaving the bundle with its
// file, as an excluded volume's did with its .nobackup, stays with the data
// hl didn't write.
func TestRemovedFileKeepsDir(t *testing.T) {
	fx := newFixture(t)
	s := spec{
		scope: "svc",
		dirs:  []bundle.Dir{{Path: "/volumes/svc-cache", Owner: owner, Mode: 0o700}},
		files: map[string]file{"/volumes/svc-cache/.nobackup": {mode: 0o644}},
	}
	fx.apply(s, false)
	fx.write("/volumes/svc-cache/_data/film", "data", 0o644)

	rep := fx.apply(spec{scope: "svc"}, false)
	assertEqual(t, "changes", changes(rep), []string{"remove /volumes/svc-cache/.nobackup"})
	fx.assertMissing("/volumes/svc-cache/.nobackup")
	assertEqual(t, "data", fx.read("/volumes/svc-cache/_data/film"), "data")
}

func TestMissingBlobReplacesNothing(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	fx.apply(s, false)
	fx.units()

	changed := fx.baseSpec()
	changed.files["/data/tool.conf"] = file{data: "a=2\n", mode: 0o644, unit: "S99tool"}
	changed.files["/data/bin/tool"] = file{data: "tool v2", mode: 0o755, unit: "S99tool"}
	partial := &blobs{entries: [][2]string{{sum("tool v2"), "tool v2"}}}

	_, err := fx.reconcile(changed.resolved(), partial, false)
	if err == nil || !strings.Contains(err.Error(), "missing blobs") {
		t.Fatalf("err = %v, want missing blobs", err)
	}
	assertEqual(t, "tool", fx.read("/data/bin/tool"), "tool v1")
	assertEqual(t, "units", fx.units(), []string(nil))
	leftovers, _ := filepath.Glob(filepath.Join(fx.root, "data", "*", "*"+tmpSuffix))
	more, _ := filepath.Glob(filepath.Join(fx.root, "data", "*"+tmpSuffix))
	if len(leftovers)+len(more) > 0 {
		t.Errorf("temp files left behind: %v %v", leftovers, more)
	}
}

func TestCorruptBlobIsRejected(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	bad := s.blobs()
	for i, e := range bad.entries {
		if e[1] == "tool v1" {
			bad.entries[i][1] = "tool v1 tampered"
		}
	}
	_, err := fx.reconcile(s.resolved(), bad, false)
	if err == nil || !strings.Contains(err.Error(), "received sha256") {
		t.Fatalf("err = %v, want a checksum error", err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "/data/bin/tool")); !os.IsNotExist(err) {
		t.Errorf("tool exists after a failed apply: %v", err)
	}
}

func TestSharedBlobWritesEveryTarget(t *testing.T) {
	fx := newFixture(t)
	s := spec{files: map[string]file{
		"/a/same": {data: "same", mode: 0o644},
		"/b/same": {data: "same", mode: 0o644},
	}}
	only := &blobs{entries: [][2]string{{sum("same"), "same"}}}
	if _, err := fx.reconcile(s.resolved(), only, false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "a", fx.read("/a/same"), "same")
	assertEqual(t, "b", fx.read("/b/same"), "same")
}

func TestObserve(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	fx.write("/data/tool.conf", "a=1\n", 0o644)

	obs, err := fx.agent.Observe(context.Background(), []string{"/data/tool.conf", "/data/missing"})
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "tool.conf", obs.Files["/data/tool.conf"].SHA256, sum("a=1\n"))
	if obs.Files["/data/missing"].Exists {
		t.Error("/data/missing reported as existing")
	}

	fx.apply(s, false)
	obs, err = fx.agent.Observe(context.Background(), []string{"/data/tool.conf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := obs.Files["/data/tool.conf"]; !ok || len(obs.Files) != 1 {
		t.Errorf("observed %v after an apply, want only /data/tool.conf", obs.Files)
	}
}

func TestConcurrentApplyIsRefused(t *testing.T) {
	fx := newFixture(t)
	unlock, err := fx.agent.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	_, err = fx.reconcile(fx.baseSpec().resolved(), &blobs{}, true)
	if err == nil || !strings.Contains(err.Error(), "another hl-agent") {
		t.Fatalf("err = %v, want a lock error", err)
	}
}

func TestWireRoundTrip(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	var buf bytes.Buffer
	var bl []wire.Blob
	for _, f := range s.files {
		data := f.data
		bl = append(bl, wire.Blob{SHA256: sum(data), Size: int64(len(data)), Open: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(data)), nil
		}})
	}
	if err := wire.WriteApply(&buf, []*wire.Resolved{s.resolved()}, bl); err != nil {
		t.Fatal(err)
	}
	bundles, r, err := wire.ReadApply(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.agent.Reconcile(context.Background(), bundles, r, false); err != nil {
		t.Fatal(err)
	}
	if err := r.Drain(); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "tool", fx.read("/data/bin/tool"), "tool v1")
}

func TestHomeModeTightened(t *testing.T) {
	fx := newFixture(t)
	if err := os.MkdirAll(filepath.Join(fx.root, "home/svc"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := symlinkSpec()
	s.dirs = append([]bundle.Dir{{Path: "/home/svc", Owner: owner, Mode: 0o700}}, s.dirs...)

	fx.apply(s, false)
	fx.assertMode("/home/svc", 0o700)
	if rep := fx.apply(s, true); len(rep.Changes) != 0 {
		t.Errorf("changes after apply: %+v", rep.Changes)
	}
}
