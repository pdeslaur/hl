package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/wire"
)

// A command refuses an option it wouldn't obey before it reads its input or
// touches the host.
func TestRunRefusesOptionsWithoutEffect(t *testing.T) {
	const (
		noDryRun    = "flag provided but not defined: -dry-run"
		noOut       = "flag provided but not defined: -out"
		noScope     = "flag provided but not defined: -scope"
		noContainer = "flag provided but not defined: -container"
	)
	for _, tc := range []struct {
		cmd  string
		args []string
		want string
	}{
		{"manifest", []string{"--dry-run"}, noDryRun},
		{"status", []string{"--dry-run"}, noDryRun},
		{"restart", []string{"--dry-run"}, noDryRun},
		{"stop", []string{"--dry-run"}, noDryRun},
		{"wait", []string{"--dry-run"}, noDryRun},
		{"run-stopped", []string{"--dry-run"}, noDryRun},
		{"devid", []string{"--dry-run"}, noDryRun},
		{"snapshot", []string{"--dry-run"}, noDryRun},
		{"manifest", []string{"--out", "f"}, noOut},
		{"status", []string{"--out", "f"}, noOut},
		{"restart", []string{"--out", "f"}, noOut},
		{"stop", []string{"--out", "f"}, noOut},
		{"wait", []string{"--out", "f"}, noOut},
		{"run-stopped", []string{"--out", "f"}, noOut},
		{"devid", []string{"--out", "f"}, noOut},
		{"apply", []string{"--out", "f"}, noOut},
		{"manifest", []string{"--scope", "svc"}, noScope},
		{"status", []string{"--scope", "svc"}, noScope},
		{"run-stopped", []string{"--scope", "svc"}, noScope},
		{"devid", []string{"--scope", "svc"}, noScope},
		{"snapshot", []string{"--scope", "svc"}, noScope},
		{"apply", []string{"--scope", "svc"}, noScope},
		{"stop", []string{"--scope", "svc", "--container", "svc-app"}, noContainer},
		{"wait", []string{"--scope", "svc", "--container", "svc-app"}, noContainer},
		// Without a scope, stdin's scopes would be restarted whole, and without
		// a name, --scope's.
		{"restart", []string{"--container", "svc-app"}, "usage: "},
		{"restart", []string{"--scope", "svc", "--container", ""}, `invalid value "" for flag -container`},
		// Options after a positional argument aren't parsed.
		{"stop", []string{"svc", "--dry-run"}, "usage: "},
		{"apply", []string{"svc", "--dry-run"}, "usage: "},
	} {
		t.Run(tc.cmd+" "+strings.Join(tc.args, " "), func(t *testing.T) {
			dir := t.TempDir()
			in := strings.NewReader("unread")
			args := append([]string{tc.cmd, "--state", "/state", "--root", dir}, tc.args...)
			err := Run(t.Context(), args, in, io.Discard)
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("Run: %v, want %q", err, tc.want)
			}
			if in.Len() != len("unread") {
				t.Error("it read its input")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("root holds %v, %v, want nothing", entries, err)
			}
		})
	}
}

func TestApplyTakesDryRun(t *testing.T) {
	var in, out bytes.Buffer
	if err := wire.WriteApply(&in, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []string{"apply", "--state", "/state", "--root", t.TempDir(), "--dry-run"}, &in, &out); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotTakesOut(t *testing.T) {
	file := filepath.Join(t.TempDir(), "snapshot.json")
	var stdout bytes.Buffer
	// --root doesn't prefix --out.
	if err := Run(t.Context(), []string{"snapshot", "--state", "/state", "--root", t.TempDir(), "--out", file}, strings.NewReader(""), &stdout); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", &stdout)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var snap wire.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Errorf("decoding the snapshot: %v", err)
	}
}

func TestDevidWritesX509PopKeysBelowRoot(t *testing.T) {
	root := t.TempDir()
	var stdout bytes.Buffer
	if err := Run(t.Context(), []string{"devid", "--state", "/state", "--root", root},
		strings.NewReader(`{"commonName":"srv01","x509pop":true}`), &stdout); err != nil {
		t.Fatal(err)
	}
	var c devid.Credential
	if err := json.Unmarshal(stdout.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	fp, err := devid.Fingerprint(c.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, devid.X509PopKey(fp))); err != nil {
		t.Errorf("no key below --root: %v", err)
	}
}

// Every command that takes a JSON request refuses an empty or malformed one.
func TestRunRefusesBadRequests(t *testing.T) {
	for cmd, what := range map[string]string{
		"manifest":    "paths",
		"status":      "scopes",
		"restart":     "scopes",
		"stop":        "scopes",
		"run-stopped": "the unit to run",
		"devid":       "the DevID request",
	} {
		for _, tc := range []struct{ name, in, want string }{
			{"empty", "", "EOF"},
			{"malformed", "x", "invalid character 'x' looking for beginning of value"},
		} {
			t.Run(cmd+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				var out bytes.Buffer
				err := Run(t.Context(), []string{cmd, "--state", dir, "--root", dir}, strings.NewReader(tc.in), &out)
				if want := "decoding " + what + ": " + tc.want; err == nil || err.Error() != want {
					t.Errorf("Run: %v, want %q", err, want)
				}
				if out.Len() != 0 {
					t.Errorf("printed %q", &out)
				}
			})
		}
	}
}

var errUnit = errors.New("unit failed")

// failingDriver fails every unit.
type failingDriver struct{}

func (failingDriver) Run(context.Context, bundle.Unit, string) error { return errUnit }
func (failingDriver) Reload(context.Context, bundle.Manager) error   { return nil }
func (failingDriver) Status(context.Context, bundle.Manager, []string) ([]wire.UnitStatus, error) {
	return nil, nil
}

// noSystem has no users or packages, and does nothing.
type noSystem struct{}

func (noSystem) LookupUser(string) (uid, gid int, ok bool, err error) { return 0, 0, false, nil }
func (noSystem) Run(context.Context, string, ...string) error         { return nil }
func (noSystem) Query(context.Context, string, ...string) ([]byte, error) {
	return nil, nil
}
func (noSystem) Command(context.Context, io.Reader, string, ...string) ([]byte, error) {
	return nil, nil
}

// applyBundle applies one bundle to an empty host, and returns what it printed.
func applyBundle(t *testing.T, res *wire.Resolved) (string, error) {
	t.Helper()
	a := &agent.Agent{
		Root:     t.TempDir(),
		StateDir: "/state",
		Drivers:  map[bundle.Init]agent.Driver{bundle.InitD: failingDriver{}},
		System:   noSystem{},
	}
	var in, out bytes.Buffer
	if err := wire.WriteApply(&in, []*wire.Resolved{res}, nil); err != nil {
		t.Fatal(err)
	}
	err := apply(t.Context(), a, &in, &out, false)
	return out.String(), err
}

func TestFailedApplyPrintsReports(t *testing.T) {
	out, err := applyBundle(t, &wire.Resolved{
		Scope: "svc",
		Units: []bundle.Unit{{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50svc"}},
	})
	if !errors.Is(err, errUnit) {
		t.Errorf("apply: %v, want %v", err, errUnit)
	}
	var reps []*wire.Report
	if err := json.Unmarshal([]byte(out), &reps); err != nil {
		t.Fatalf("decoding the reports %q: %v", out, err)
	}
	if len(reps) != 1 || reps[0].Scope != "svc" {
		t.Errorf("printed %s, want one report for svc", out)
	}
}

// newScopeHost is a host whose manifest gives svc one main unit and a container,
// init scripts logging their verbs to the returned file, the container's after
// its name.
func newScopeHost(t *testing.T) (root, log string) {
	t.Helper()
	root = t.TempDir()
	log = filepath.Join(root, "log")
	script := "#!/bin/sh\necho $1 >> " + log + "\n"
	manifest := `{"version": 1, "units": [{"manager": {"init": "initd"}, "name": "S50svc", "main": true, "scope": "svc"},
		{"manager": {"init": "initd"}, "name": "svc-app.service", "partOf": "S50svc", "scope": "svc"}]}`
	for p, f := range map[string]struct {
		data string
		mode os.FileMode
	}{
		"etc/init.d/S50svc":          {script, 0o755},
		"etc/init.d/svc-app.service": {"#!/bin/sh\necho svc-app $1 >> " + log + "\n", 0o755},
		"state/manifest.json":        {manifest, 0o600},
	} {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.data), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	return root, log
}

// Restart and stop act on --scope's scope without reading stdin, or on stdin's.
func TestScope(t *testing.T) {
	for _, cmd := range []string{"restart", "stop"} {
		for _, tc := range []struct {
			name, in string
			args     []string
			fails    string
		}{
			{name: "option", in: "unread", args: []string{"--scope", "svc"}},
			{name: "stdin", in: `["svc"]`},
			{name: "unknown", in: `["svc"]`, args: []string{"--scope", "other"}, fails: "other has no main unit"},
			{name: "empty", in: `["svc"]`, args: []string{"--scope", ""}, fails: " has no main unit"},
		} {
			t.Run(cmd+"/"+tc.name, func(t *testing.T) {
				root, log := newScopeHost(t)
				in := strings.NewReader(tc.in)
				err := Run(t.Context(), append([]string{cmd, "--state", "/state", "--root", root}, tc.args...), in, io.Discard)
				if tc.args != nil && in.Len() != len(tc.in) {
					t.Error("it read its input")
				}
				ran, _ := os.ReadFile(log)
				if tc.fails != "" {
					if err == nil || !strings.HasPrefix(err.Error(), tc.fails) || ExitStatus(err) != 1 {
						t.Errorf("Run: %v, status %d, want %q and 1", err, ExitStatus(err), tc.fails)
					}
					if len(ran) != 0 {
						t.Errorf("the unit ran %q", ran)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if string(ran) != cmd+"\n" {
					t.Errorf("the unit ran %q, want %s", ran, cmd)
				}
			})
		}
	}
}

// --container restarts that container, and not the scope's main unit.
func TestRestartTakesContainer(t *testing.T) {
	root, log := newScopeHost(t)
	in := strings.NewReader("unread")
	if err := Run(t.Context(), []string{"restart", "--state", "/state", "--root", root, "--scope", "svc", "--container", "svc-app"}, in, io.Discard); err != nil {
		t.Fatal(err)
	}
	if in.Len() != len("unread") {
		t.Error("it read its input")
	}
	if ran, err := os.ReadFile(log); err != nil || string(ran) != "svc-app restart\n" {
		t.Errorf("ran %q, %v, want the container's restart alone", ran, err)
	}
}

func TestWaitTakesScope(t *testing.T) {
	root, log := newScopeHost(t)
	args := []string{"wait", "--state", "/state", "--root", root}
	if err := Run(t.Context(), args, strings.NewReader(""), io.Discard); err == nil || !strings.HasPrefix(err.Error(), "usage: ") {
		t.Errorf("without --scope: %v, want the usage", err)
	}
	// other has no containers to wait for.
	if err := Run(t.Context(), append(args, "--scope", "other"), strings.NewReader(""), io.Discard); err != nil {
		t.Error(err)
	}
	if ran, err := os.ReadFile(log); err == nil {
		t.Errorf("the unit ran %q", ran)
	}
}

// main exits with bundle.ExitReboot only if ExitStatus finds agent.ErrReboot.
func TestApplyReturnsErrReboot(t *testing.T) {
	_, err := applyBundle(t, &wire.Resolved{
		Scope:    "svc",
		Platform: bundle.Platform{Packages: bundle.Transactional},
		Packages: []string{"restic"},
	})
	if !errors.Is(err, agent.ErrReboot) {
		t.Errorf("apply: %v, want %v", err, agent.ErrReboot)
	}
	if got := ExitStatus(err); got != bundle.ExitReboot {
		t.Errorf("status = %d, want %d", got, bundle.ExitReboot)
	}
}
