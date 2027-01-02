package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/internal/wire"
)

// TestMain registers stand-ins for the hl-agent and hlet builds, so the tests
// don't need generated ones.
func TestMain(m *testing.M) {
	hl.RegisterAgentBins(fstest.MapFS{
		"hl-agent-linux-amd64": {Data: []byte("hl-agent for linux/amd64\n")},
		"hlet-linux-amd64":     {Data: []byte("hlet for linux/amd64\n")},
	})
	os.Exit(m.Run())
}

// fakeLabSpec places site, whose volume is backed up, scratch, whose volume
// isn't, and plain, which has none, on new. The hosts old and spare have a
// service each, so checkNotElsewhere asks them.
const fakeLabSpec = `package lab

import "github.com/pdeslaur/hl"

hl.#Lab

hosts: [Name=string]: {
	platform: {
		arch:      "amd64"
		stateDir:  "/var/lib/hl"
		init:      "systemd"
		packages:  "apt"
		lsm:       "apparmor"
		netconfig: "netplan"
	}
	ssh: host: "\(Name).invalid"
}
hosts: {old: {}, new: {}, spare: {}}

services: [string]: containers: app: image: "docker.io/traefik/whoami:v1"
services: {
	site: {
		host: "new"
		uid:  2001
		containers: app: volumes: "/data": "data"
		backup: restic: {
			repository: "/srv/backups"
			password: env: "HL_TEST_RESTIC_PASSWORD"
		}
	}
	scratch: {
		host: "new"
		uid:  2002
		containers: app: volumes: "/data": "data"
	}
	plain: {host: "new", uid: 2003}
	"on-old": {host: "old", uid: 2004}
	"on-spare": {host: "spare", uid: 2005}
}
`

// fakeLab is a lab whose hosts are fakes, connected to through cfg. It
// records what hl asks of them.
type fakeLab struct {
	cfg *config

	mu    sync.Mutex
	hosts map[string]*fakeHost
	calls []string
	open  map[string]int // connections not closed yet, by host
}

// fakeHost is the state of a host, as its agent would report it.
type fakeHost struct {
	// has holds the services applied on the host.
	has map[string]bool
	// layer is the report of planning the host layer.
	layer wire.Report
	// missingPackages is whether services' packages are yet to install.
	missingPackages bool
	// unreachable fails connections.
	unreachable bool
	// fail holds the errors of calls, by what fakeLab.record names them.
	fail map[string]error
}

// exitStatus is the error of a command that exited with a status over SSH.
type exitStatus int

func (e exitStatus) Error() string   { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitStatus) ExitStatus() int { return int(e) }

// newFakeLab returns a lab where old has every service the spec places on
// new, and checks once the test ends that every connection was closed.
func newFakeLab(t *testing.T) *fakeLab {
	t.Helper()
	t.Setenv("HL_TEST_RESTIC_PASSWORD", "password")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lab.cue"), []byte(fakeLabSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	l := &fakeLab{hosts: map[string]*fakeHost{}, open: map[string]int{}}
	for _, h := range []string{"old", "new", "spare"} {
		l.hosts[h] = &fakeHost{has: map[string]bool{}, fail: map[string]error{}}
	}
	for _, name := range []string{"site", "scratch", "plain"} {
		l.hosts["old"].has[name] = true
	}
	l.hosts["new"].missingPackages = true
	l.cfg = &config{Spec: dir, Cache: t.TempDir(), dial: l.dial}
	t.Cleanup(func() {
		if open := l.openHosts(); len(open) > 0 {
			t.Errorf("connections left open to %v", open)
		}
	})
	return l
}

func (l *fakeLab) spec(t *testing.T) *spec.Spec {
	t.Helper()
	s, err := spec.Load(t.Context(), l.cfg.Spec, l.cfg.Cache)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (l *fakeLab) dial(name string) (transport.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.hosts[name]
	if !ok {
		return nil, fmt.Errorf("no fake host %q", name)
	}
	if h.unreachable {
		return nil, fmt.Errorf("%s is unreachable", name)
	}
	l.open[name]++
	return &fakeConn{lab: l, name: name, host: h}, nil
}

// openHosts returns the hosts with a connection open.
func (l *fakeLab) openHosts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var hosts []string
	for h, n := range l.open {
		if n > 0 {
			hosts = append(hosts, h)
		}
	}
	slices.Sort(hosts)
	return hosts
}

// asked returns every recorded call, sorted: hosts are asked concurrently.
func (l *fakeLab) asked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Sorted(slices.Values(l.calls))
}

// changes returns the recorded calls that change a host, in order.
func (l *fakeLab) changes() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var changes []string
	for _, c := range l.calls {
		if !strings.Contains(c, ": plan ") && !strings.Contains(c, ": status ") {
			changes = append(changes, c)
		}
	}
	return changes
}

// run runs a command on the lab, with no answer to what it asks on stdin. It
// returns what the command printed and logged: eachHost only logs the errors
// of hosts.
func (l *fakeLab) run(t *testing.T, cmd *cobra.Command, args ...string) (output, log string, err error) {
	t.Helper()
	// hl takes the null device for a terminal, whose answer is then empty. The
	// question goes there too.
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdin, stdout, stderr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = null, out, null
	defer func() { os.Stdin, os.Stdout, os.Stderr = stdin, stdout, stderr }()

	var logged bytes.Buffer
	cmd.SetArgs(args)
	cmd.SetOut(out)
	cmd.SetErr(io.Discard)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err = cmd.ExecuteContext(clog.WithLogger(t.Context(), clog.New(slog.NewTextHandler(&logged, nil))))
	data, readErr := os.ReadFile(out.Name())
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(data), logged.String(), err
}

// fakeConn is a connection to a fake host. It answers the commands of
// deploy.Session as hl-agent would.
type fakeConn struct {
	lab    *fakeLab
	name   string
	host   *fakeHost
	closed bool
}

func (c *fakeConn) Close() error {
	c.lab.mu.Lock()
	defer c.lab.mu.Unlock()
	if c.closed {
		return errors.New("already closed")
	}
	c.closed = true
	c.lab.open[c.name]--
	return nil
}

func (c *fakeConn) Run(_ context.Context, cmd string, stdin io.Reader, stdout, _ io.Writer) error {
	c.lab.mu.Lock()
	defer c.lab.mu.Unlock()
	if c.closed {
		return errors.New("the connection is closed")
	}
	if strings.HasPrefix(cmd, "uname -m") {
		_, err := io.WriteString(stdout, "x86_64\ninstalled\n")
		return err
	}
	// The command is the agent's path, a subcommand, then flags.
	args := strings.Fields(cmd)
	if len(args) < 2 {
		return fmt.Errorf("unexpected command %q", cmd)
	}
	switch args[1] {
	case "manifest":
		return json.NewEncoder(stdout).Encode(wire.Observed{})
	case "status":
		return c.status(stdin, stdout)
	case "run-stopped":
		return c.runStopped(stdin)
	case "apply":
		return c.apply(stdin, stdout, slices.Contains(args, "--dry-run"))
	}
	return fmt.Errorf("unexpected command %q", cmd)
}

// record records a call, and returns the error it's set to fail with.
func (c *fakeConn) record(format string, args ...any) error {
	call := fmt.Sprintf(format, args...)
	c.lab.calls = append(c.lab.calls, c.name+": "+call)
	return c.host.fail[call]
}

func (c *fakeConn) status(stdin io.Reader, stdout io.Writer) error {
	var scopes []string
	if err := json.NewDecoder(stdin).Decode(&scopes); err != nil {
		return err
	}
	if err := c.record("status %s", strings.Join(scopes, " ")); err != nil {
		return err
	}
	statuses := make([]wire.Status, len(scopes))
	for i, scope := range scopes {
		statuses[i].Scope = scope
		if c.host.has[scope] {
			statuses[i].Applied = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	return json.NewEncoder(stdout).Encode(statuses)
}

func (c *fakeConn) runStopped(stdin io.Reader) error {
	var r wire.StoppedRun
	if err := json.NewDecoder(stdin).Decode(&r); err != nil {
		return err
	}
	after := "start"
	if r.KeepStopped {
		after = "stay stopped"
	}
	return c.record("run %s, then %s", r.Unit.Name, after)
}

func (c *fakeConn) apply(stdin io.Reader, stdout io.Writer, dryRun bool) error {
	bundles, blobs, err := wire.ReadApply(stdin)
	if err != nil {
		return err
	}
	if err := blobs.Drain(); err != nil {
		return err
	}
	var reps []wire.Report
	var failed error
	for _, b := range bundles {
		var rep wire.Report
		var call string
		switch {
		case b.Scope == wire.ScopeHost:
			call, rep = "host layer", c.host.layer
		case b.PackagesOnly:
			call = "packages of " + b.Scope
			if c.host.missingPackages {
				rep.Changes = []wire.Change{{Kind: wire.Create, Path: "package podman"}}
			}
		case b.Empty():
			call = "removal of " + b.Scope
			if c.host.has[b.Scope] {
				rep.Changes = []wire.Change{{Kind: wire.Remove, Path: "/etc/" + b.Scope}}
			}
		default:
			call = b.Scope
			if b.HoldMain {
				call += ", pod stopped"
			}
			if !c.host.has[b.Scope] {
				rep.Changes = []wire.Change{{Kind: wire.Create, Path: "/etc/" + b.Scope}}
			}
		}
		rep.Scope, rep.DryRun = b.Scope, dryRun
		reps = append(reps, rep)
		verb := "apply"
		if dryRun {
			verb = "plan"
		}
		if failed = c.record("%s %s", verb, call); failed != nil {
			break
		}
		if dryRun {
			continue
		}
		if b.PackagesOnly {
			c.host.missingPackages = false
		} else {
			c.host.has[b.Scope] = !b.Empty()
		}
	}
	if len(reps) < len(bundles) {
		return failed
	}
	return errors.Join(json.NewEncoder(stdout).Encode(reps), failed)
}

// rebootNeeded is how hl-agent apply exits when the packages it installed
// wait for a reboot.
const rebootNeeded = exitStatus(bundle.ExitReboot)
