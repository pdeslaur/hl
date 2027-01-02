package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agentbin"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/secrets"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/internal/wire"
)

// agentBinary is hl-agent built for this machine, outside the repo.
var agentBinary agentbin.Binary

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "hl-agent-test-*")
	if err != nil {
		panic(err)
	}
	exe := filepath.Join(dir, "hl-agent")
	cmd := exec.Command("go", "build", "-o", exe, "../../cmd/hl-agent")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		panic(err)
	}
	h := sha256.Sum256(data)
	agentBinary = agentbin.Binary{Data: data, SHA256: hex.EncodeToString(h[:])}
	os.RemoveAll(dir)
	os.Exit(m.Run())
}

type fakeSecrets struct {
	values map[string]string
	calls  int
}

func (f *fakeSecrets) ResolveAll(_ context.Context, refs []string) (map[string]string, error) {
	f.calls++
	out := map[string]string{}
	for _, r := range refs {
		v, ok := f.values[r]
		if !ok {
			return nil, fmt.Errorf("no secret %s", r)
		}
		out[r] = v
	}
	return out, nil
}

// countingConn records the commands run and the bytes sent to each.
type countingConn struct {
	transport.Local
	cmds  []string
	stdin []int64
}

func (c *countingConn) Run(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error {
	var n int64
	if stdin != nil {
		cr := &countReader{r: stdin}
		defer func() { n = cr.n; c.stdin = append(c.stdin, n) }()
		stdin = cr
	} else {
		c.stdin = append(c.stdin, 0)
	}
	c.cmds = append(c.cmds, cmd)
	return c.Local.Run(ctx, cmd, stdin, stdout, stderr)
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func tarball(t *testing.T, name, data string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg})
	tw.Write([]byte(data))
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

type harness struct {
	t    *testing.T
	root string
	d    *Deployer
	b    *bundle.Bundle
	conn *countingConn
	sec  *fakeSecrets
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	archive := tarball(t, "tool", "tool binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	t.Cleanup(srv.Close)
	h := sha256.Sum256(archive)

	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	script := func(name string) []bundle.Part {
		return []bundle.Part{bundle.Text(fmt.Sprintf("#!/bin/sh\necho \"%s $1\" >> %s/units.log\n", name, root))}
	}
	initd := bundle.Manager{Init: bundle.InitD}
	sec := &fakeSecrets{values: map[string]string{"KEY": "test-key"}}
	return &harness{
		t:    t,
		root: root,
		sec:  sec,
		conn: &countingConn{},
		d: &Deployer{
			Secrets:  secrets.Providers{"op": sec},
			HTTP:     srv.Client(),
			CacheDir: t.TempDir(),
			Agent:    func(string) (agentbin.Binary, error) { return agentBinary, nil },
			Root:     root,
		},
		b: &bundle.Bundle{
			Host:     "test",
			Scope:    wire.ScopeHost,
			Platform: bundle.Platform{Arch: "test", StateDir: "/state", Init: bundle.InitD},
			Dirs:     []bundle.Dir{{Path: "/opt/tool/bin", Owner: owner, Mode: 0o700}},
			Files: []bundle.File{
				{Path: "/opt/tool/bin/tool", Owner: owner, Mode: 0o755, Unit: "S99tool",
					Artifact: &bundle.Artifact{URL: srv.URL + "/tool.tar.gz", SHA256: hex.EncodeToString(h[:]), Extract: "tool"}},
				{Path: "/opt/tool/tool.env", Owner: owner, Mode: 0o600, Unit: "S99tool", Parts: []bundle.Part{
					bundle.Text("PASSWORD="), {Secret: &bundle.Secret{Provider: "op", Ref: "KEY", HMAC: "console"}}, bundle.Text("\n"),
				}},
				{Path: "/opt/tool/tool.conf", Owner: owner, Mode: 0o644, Unit: "S99tool", Parts: []bundle.Part{bundle.Text("a=1\nb=2\n")}},
				{Path: "/etc/init.d/S99tool", Owner: owner, Mode: 0o755, Unit: "S99tool", Parts: script("S99tool")},
				{Path: "/etc/init.d/S15firewall", Owner: owner, Mode: 0o755, Unit: "S15firewall", Parts: script("S15firewall")},
			},
			Units: []bundle.Unit{
				{Manager: initd, Name: "S99tool", OnChange: bundle.Restart},
				{Manager: initd, Name: "S15firewall", OnChange: bundle.Start},
			},
		},
	}
}

func (h *harness) session() (*Session, *Materialized) {
	h.t.Helper()
	ctx := context.Background()
	ms, err := h.d.Materialize(ctx, []*bundle.Bundle{h.b})
	if err != nil {
		h.t.Fatal(err)
	}
	m := ms[0]
	s, err := h.d.Connect(ctx, h.conn, h.b.Host, h.b.Platform)
	if err != nil {
		h.t.Fatal(err)
	}
	return s, m
}

func (h *harness) plan() *wire.Report {
	h.t.Helper()
	s, m := h.session()
	reps, err := s.Plan(context.Background(), []*Materialized{m})
	if err != nil {
		h.t.Fatal(err)
	}
	return reps[0]
}

func (h *harness) apply() *wire.Report {
	h.t.Helper()
	s, m := h.session()
	ms := []*Materialized{m}
	obs, err := s.Observe(context.Background(), ms)
	if err != nil {
		h.t.Fatal(err)
	}
	reps, err := s.Apply(context.Background(), ms, obs)
	if err != nil {
		h.t.Fatal(err)
	}
	return reps[0]
}

func (h *harness) read(p string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.root, p))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *harness) units() string {
	b, _ := os.ReadFile(filepath.Join(h.root, "units.log"))
	os.Remove(filepath.Join(h.root, "units.log"))
	// A plan asks for units' status, which changes nothing.
	var acts []string
	for line := range strings.Lines(string(b)) {
		if !strings.HasSuffix(strings.TrimSpace(line), " status") {
			acts = append(acts, strings.TrimSpace(line))
		}
	}
	return strings.TrimSpace(strings.Join(acts, "\n"))
}

func writes(r *wire.Report) int {
	n := 0
	for _, c := range r.Changes {
		if c.Writes() {
			n++
		}
	}
	return n
}

func TestPlanApplyPlan(t *testing.T) {
	h := newHarness(t)

	rep := h.plan()
	if !rep.DryRun || writes(rep) != 6 {
		t.Fatalf("first plan = %+v, want 6 writes", rep.Changes)
	}
	if _, err := os.Stat(filepath.Join(h.root, "opt")); !os.IsNotExist(err) {
		t.Fatalf("plan wrote files: %v", err)
	}
	if u := h.units(); u != "" {
		t.Fatalf("plan ran units: %s", u)
	}

	rep = h.apply()
	if writes(rep) != 6 {
		t.Errorf("first apply = %+v, want 6 writes", rep.Changes)
	}
	if got := h.read("/opt/tool/bin/tool"); got != "tool binary" {
		t.Errorf("tool = %q", got)
	}
	if got, want := h.read("/opt/tool/tool.env"), "PASSWORD="+secrets.HMAC("test-key", "console")+"\n"; got != want {
		t.Errorf("tool.env = %q, want %q", got, want)
	}
	if got, want := h.units(), "S99tool restart\nS15firewall start"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}

	rep = h.plan()
	if writes(rep) != 0 || len(rep.Changes) != 0 {
		t.Errorf("plan after apply = %+v, want no changes", rep.Changes)
	}

	h.conn.cmds, h.conn.stdin = nil, nil
	rep = h.apply()
	if writes(rep) != 0 {
		t.Errorf("second apply = %+v, want no writes", rep.Changes)
	}
	if got, want := h.units(), "S99tool start\nS15firewall start"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}
	// check, manifest, apply: no agent upload, and no blobs in the apply.
	if len(h.conn.cmds) != 3 {
		t.Fatalf("ran %d commands, want 3: %q", len(h.conn.cmds), h.conn.cmds)
	}
	if n := h.conn.stdin[2]; n > 4096 {
		t.Errorf("second apply sent %d bytes, want only the resolved bundle", n)
	}
}

func TestAgentInstalledOnce(t *testing.T) {
	h := newHarness(t)
	h.plan()
	h.plan()
	installs := 0
	for _, c := range h.conn.cmds {
		if strings.Contains(c, "cat >") {
			installs++
		}
	}
	if installs != 1 {
		t.Errorf("installed the agent %d times, want 1", installs)
	}
	bins, _ := filepath.Glob(filepath.Join(h.root, "state", "bin", "hl-agent-*"))
	if len(bins) != 1 || filepath.Base(bins[0]) != "hl-agent-"+agentBinary.SHA256 {
		t.Errorf("agent binaries = %v", bins)
	}
}

// cutConn ends every upload after its first 1000 bytes, as a dropped
// connection does.
type cutConn struct{ transport.Local }

func (c cutConn) Run(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error {
	if stdin != nil {
		stdin = io.LimitReader(stdin, 1000)
	}
	return c.Local.Run(ctx, cmd, stdin, stdout, stderr)
}

// An upload cut short installs nothing, and leaves the agent in use alone.
func TestCutUploadInstallsNothing(t *testing.T) {
	h := newHarness(t)
	bin := filepath.Join(h.root, "state", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "hl-agent-0000"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("hl-agent-0000", filepath.Join(bin, "hl-agent")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.d.Connect(t.Context(), cutConn{}, "test", h.b.Platform); err == nil {
		t.Error("Connect succeeded with a truncated agent")
	}
	if got, err := os.Readlink(filepath.Join(bin, "hl-agent")); err != nil || got != "hl-agent-0000" {
		t.Errorf("hl-agent links to %q (%v), want the old agent", got, err)
	}
	if got, _ := filepath.Glob(filepath.Join(bin, "hl-agent-*")); len(got) != 1 {
		t.Errorf("agent binaries = %v, want only the old one", got)
	}
}

// A truncated agent already in place is installed again.
func TestTruncatedAgentIsReplaced(t *testing.T) {
	h := newHarness(t)
	h.plan()
	exe := filepath.Join(h.root, "state", "bin", "hl-agent-"+agentBinary.SHA256)
	if err := os.Truncate(exe, 1000); err != nil {
		t.Fatal(err)
	}
	h.plan()
	if got, err := os.ReadFile(exe); err != nil || !bytes.Equal(got, agentBinary.Data) {
		t.Errorf("the agent is %d bytes (%v), want %d", len(got), err, len(agentBinary.Data))
	}
}

func TestOldAgentsAreRemoved(t *testing.T) {
	h := newHarness(t)
	old := filepath.Join(h.root, "state", "bin", "hl-agent-0000")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.plan()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("old agent still there: %v", err)
	}
}

func TestFirmwareWipeIsRestored(t *testing.T) {
	h := newHarness(t)
	h.apply()
	h.units()
	if err := os.Remove(filepath.Join(h.root, "/etc/init.d/S99tool")); err != nil {
		t.Fatal(err)
	}

	rep := h.plan()
	if len(rep.Changes) != 1 || rep.Changes[0].Kind != wire.Restore || rep.Changes[0].Path != "/etc/init.d/S99tool" {
		t.Fatalf("plan = %+v, want a restore of S99tool", rep.Changes)
	}
	h.apply()
	if got, want := h.units(), "S99tool restart\nS15firewall start"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}
}

func TestPrintShowsDiff(t *testing.T) {
	h := newHarness(t)
	h.apply()
	if err := os.WriteFile(filepath.Join(h.root, "/opt/tool/tool.conf"), []byte("a=1\nb=3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.root, "/opt/tool/tool.env"), []byte("PASSWORD=hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, m := h.session()
	reps, err := s.Plan(context.Background(), []*Materialized{m})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Print(&out, "test", m, reps[0], false)
	got := out.String()
	for _, want := range []string{
		"test: 2 changes, 1 unit actions planned",
		"~ update  /opt/tool/tool.conf  (content, modified on host)",
		"- b=3",
		"+ b=2",
		"↻ restart S99tool",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "hunter2") || strings.Contains(got, "PASSWORD=") {
		t.Errorf("output reveals a sensitive file:\n%s", got)
	}
}

func TestPrintShowsRedactedDiff(t *testing.T) {
	h := newHarness(t)
	h.apply()
	env := &h.b.Files[1]
	env.Parts = append(env.Parts, bundle.Text("USER=tool\n"))

	plan := func() string {
		t.Helper()
		s, m := h.session()
		reps, err := s.Plan(context.Background(), []*Materialized{m})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		Print(&out, "test", m, reps[0], false)
		return out.String()
	}
	secret := secrets.HMAC("test-key", "console")

	got := plan()
	for _, want := range []string{
		"~ update  /opt/tool/tool.env  (content)",
		"  PASSWORD=REDACTED",
		"+ USER=tool",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, secret) {
		t.Errorf("output reveals a secret:\n%s", got)
	}

	// A rotated secret changes the file, but not its redacted contents.
	h.apply()
	h.sec.values["KEY"] = "rotated-key"
	got = plan()
	if !strings.Contains(got, "~ update  /opt/tool/tool.env  (content)") {
		t.Errorf("output lacks the rotation:\n%s", got)
	}
	if strings.Contains(got, "PASSWORD") || strings.Contains(got, secret) || strings.Contains(got, secrets.HMAC("rotated-key", "console")) {
		t.Errorf("output reveals a sensitive file:\n%s", got)
	}
}

func TestSecretsResolvedOnce(t *testing.T) {
	h := newHarness(t)
	h.b.Files = append(h.b.Files, bundle.File{Path: "/opt/tool/other.env", Owner: h.b.Files[0].Owner, Mode: 0o600,
		Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "op", Ref: "KEY"}}}})
	if _, err := h.d.Materialize(context.Background(), []*bundle.Bundle{h.b}); err != nil {
		t.Fatal(err)
	}
	if h.sec.calls != 1 {
		t.Errorf("ResolveAll called %d times, want 1", h.sec.calls)
	}
}

func TestDiff(t *testing.T) {
	for _, tt := range []struct{ name, a, b, want string }{
		{"middle", "1\n2\n3\n4\n5\n6\n7\n8\n", "1\n2\n3\n4\nfive\n6\n7\n8\n", "  3\n  4\n- 5\n+ five\n  6\n  7\n"},
		{"two changes", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\ntwo\n3\n4\n5\n6\n7\neight\n9\n", "  1\n- 2\n+ two\n  3\n  4\n…\n  6\n  7\n- 8\n+ eight\n  9\n"},
		{"first line", "1\n2\n3\n4\n", "one\n2\n3\n4\n", "- 1\n+ one\n  2\n  3\n"},
		{"last line", "1\n2\n3\n4\n", "1\n2\n3\nfour\n", "  2\n  3\n- 4\n+ four\n"},
		{"identical", "1\n2\n", "1\n2\n", ""},
		{"from empty", "", "1\n2\n", "+ 1\n+ 2\n"},
		{"to empty", "1\n2\n", "", "- 1\n- 2\n"},
		{"repeated line added", "1\n1\n", "1\n1\n1\n", "  1\n  1\n+ 1\n"},
		{"repeated line removed", "1\n1\n1\n", "1\n1\n", "  1\n  1\n- 1\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Diff(tt.a, tt.b); got != tt.want {
				t.Errorf("Diff:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// scriptedConn records the commands run and answers each with the next reply.
type scriptedConn struct {
	replies []string
	cmds    []string
}

func (c *scriptedConn) Run(_ context.Context, cmd string, stdin io.Reader, stdout, _ io.Writer) error {
	c.cmds = append(c.cmds, cmd)
	if len(c.cmds) > len(c.replies) {
		return fmt.Errorf("unexpected command: %s", cmd)
	}
	if stdin != nil {
		if _, err := io.Copy(io.Discard, stdin); err != nil {
			return err
		}
	}
	_, err := io.WriteString(stdout, c.replies[len(c.cmds)-1])
	return err
}

func (c *scriptedConn) Close() error { return nil }

// realHostDeployer has no Root, as on real hosts, and a fake agent.
func realHostDeployer() *Deployer {
	return &Deployer{Agent: func(string) (agentbin.Binary, error) {
		return agentbin.Binary{Data: []byte("agent"), SHA256: strings.Repeat("a", 64)}, nil
	}}
}

// Every command of a session goes through sudo, whole, on a platform that
// needs it, and none does on others.
func TestSudoWrapsEveryCommand(t *testing.T) {
	ctx := context.Background()
	ms := []*Materialized{{Resolved: &wire.Resolved{}}}
	steps := []struct {
		name, reply string
		run         func(*Session) error
	}{
		{"Observe", "{}", func(s *Session) error { _, err := s.Observe(ctx, ms); return err }},
		{"Plan", "[{}]", func(s *Session) error { _, err := s.Plan(ctx, ms); return err }},
		{"Apply", "[{}]", func(s *Session) error { _, err := s.Apply(ctx, ms, &wire.Observed{}); return err }},
		{"Status", "[{}]", func(s *Session) error { _, err := s.Status(ctx, []string{"svc"}); return err }},
		{"Restart", "", func(s *Session) error { return s.Restart(ctx, []string{"svc"}) }},
		{"Stop", "", func(s *Session) error { return s.Stop(ctx, []string{"svc"}) }},
		{"RunStopped", "", func(s *Session) error { return s.RunStopped(ctx, wire.StoppedRun{}) }},
		{"DevID", "{}", func(s *Session) error { _, err := s.DevID(ctx, devid.Request{}); return err }},
	}
	names := []string{"check", "install"}
	replies := []string{"x86_64\n", ""}
	for _, step := range steps {
		names = append(names, step.name)
		replies = append(replies, step.reply)
	}
	commands := func(sudo bool) []string {
		t.Helper()
		conn := &scriptedConn{replies: replies}
		s, err := realHostDeployer().Connect(ctx, conn, "test", bundle.Platform{Arch: "amd64", StateDir: "/var/lib/hl", Sudo: sudo})
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			if err := step.run(s); err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
		}
		if len(conn.cmds) != len(names) {
			t.Fatalf("ran %d commands, want %d:\n%s", len(conn.cmds), len(names), strings.Join(conn.cmds, "\n"))
		}
		return conn.cmds
	}

	plain, wrapped := commands(false), commands(true)
	for i, name := range names {
		if strings.Contains(plain[i], "sudo") {
			t.Errorf("%s uses sudo on a platform without it: %s", name, plain[i])
		}
		if want := "sudo -n sh -c " + transport.Quote(plain[i]); wrapped[i] != want {
			t.Errorf("%s:\n got %s\nwant %s", name, wrapped[i], want)
		}
	}
}

func TestConnectChecksArch(t *testing.T) {
	for _, tt := range []struct {
		name, arch, reply string
		ok                bool
	}{
		{"arm", "arm", "armv7l\n", true},
		{"arm64", "arm64", "aarch64\n", true},
		{"amd64", "amd64", "x86_64\n", true},
		{"mismatch", "arm64", "x86_64\n", false},
		{"mismatch with the agent installed", "arm64", "x86_64\ninstalled\n", false},
		{"empty", "arm64", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn := &scriptedConn{replies: []string{tt.reply, ""}}
			_, err := realHostDeployer().Connect(context.Background(), conn, "test", bundle.Platform{Arch: tt.arch, StateDir: "/var/lib/hl"})
			want := 1 // the check
			if tt.ok {
				want = 2 // the check and the install
			}
			if (err == nil) != tt.ok {
				t.Errorf("Connect: %v, want success %t", err, tt.ok)
			}
			if len(conn.cmds) != want {
				t.Errorf("ran %d commands, want %d:\n%s", len(conn.cmds), want, strings.Join(conn.cmds, "\n"))
			}
		})
	}
}

// A host layer and a service go in one manifest and one apply exchange, and
// each gets its own report.
func TestOneExchangePerHost(t *testing.T) {
	h := newHarness(t)
	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	svc := &bundle.Bundle{
		Host:     h.b.Host,
		Scope:    "svc",
		Platform: h.b.Platform,
		Files: []bundle.File{
			{Path: "/opt/svc/svc.conf", Owner: owner, Mode: 0o644, Unit: "S50svc", Parts: []bundle.Part{bundle.Text("svc=1\n")}},
			{Path: "/etc/init.d/S50svc", Owner: owner, Mode: 0o755, Unit: "S50svc", Parts: []bundle.Part{
				bundle.Text(fmt.Sprintf("#!/bin/sh\necho \"S50svc $1\" >> %s/units.log\n", h.root)),
			}},
		},
		Units: []bundle.Unit{{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50svc", OnChange: bundle.Restart}},
	}
	h.b.Scope = wire.ScopeHost

	ctx := context.Background()
	ms, err := h.d.Materialize(ctx, []*bundle.Bundle{h.b, svc})
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.d.Connect(ctx, h.conn, h.b.Host, h.b.Platform)
	if err != nil {
		t.Fatal(err)
	}
	h.conn.cmds, h.conn.stdin = nil, nil

	obs, err := s.Observe(ctx, ms)
	if err != nil {
		t.Fatal(err)
	}
	reps, err := s.Apply(ctx, ms, obs)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.conn.cmds) != 2 {
		t.Fatalf("ran %d commands, want manifest and apply: %q", len(h.conn.cmds), h.conn.cmds)
	}
	if len(reps) != 2 || reps[0].Scope != wire.ScopeHost || reps[1].Scope != "svc" {
		t.Fatalf("reports = %+v, want host then svc", reps)
	}
	if writes(reps[0]) != 6 || writes(reps[1]) != 2 {
		t.Errorf("writes = %d and %d, want 6 and 2", writes(reps[0]), writes(reps[1]))
	}
	// The host layer's units run before the service's.
	if got, want := h.units(), "S99tool restart\nS15firewall start\nS50svc restart"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}
	if got := h.read("/opt/svc/svc.conf"); got != "svc=1\n" {
		t.Errorf("svc.conf = %q", got)
	}

	h.conn.cmds = nil
	reps, err = s.Plan(ctx, ms)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.conn.cmds) != 1 || len(reps[0].Changes)+len(reps[1].Changes) != 0 {
		t.Errorf("plan after apply ran %q and reported %+v, want one exchange and no changes", h.conn.cmds, reps)
	}
}

func TestRenderBcrypt(t *testing.T) {
	parts := []bundle.Part{
		bundle.Text("password = \""), {Secret: &bundle.Secret{Provider: "op", Ref: "KEY", HMAC: "anki", Bcrypt: true}}, bundle.Text("\"\n"),
	}
	got, err := render(parts, map[secrets.Ref]string{{Provider: "op", Ref: "KEY"}: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	// secrets.Bcrypt("test-key", "anki"), written out: computing it again would
	// double the test's cost.
	const hash = "$2b$14$tbKhXv9M/T6SjWipPnUkyuIjpp0tM9p4RRwKcBZmpCEuJX02uQM7."
	if want := "password = \"" + hash + "\"\n"; string(got) != want {
		t.Errorf("render = %q, want %q", got, want)
	}
}

// TestRenderDotenv checks that a secret for lego's env file is quoted once
// derived, and that any other is left alone.
func TestRenderDotenv(t *testing.T) {
	const multiline = "hunter2\nHTTPS_PROXY=http://evil"
	values := map[secrets.Ref]string{
		{Provider: "op", Ref: "KEY"}:       "test-key",
		{Provider: "op", Ref: "SPECIAL"}:   "pa #$s",
		{Provider: "op", Ref: "MULTILINE"}: multiline,
	}
	for _, tc := range []struct {
		name   string
		secret bundle.Secret
		want   string
	}{
		{"plain", bundle.Secret{Ref: "SPECIAL", Dotenv: true}, "'pa #$s'"},
		{"hmac", bundle.Secret{Ref: "SPECIAL", HMAC: "console", Dotenv: true}, secrets.HMAC("pa #$s", "console")},
		// TestRenderBcrypt's hash, escaped.
		{"bcrypt", bundle.Secret{Ref: "KEY", HMAC: "anki", Bcrypt: true, Dotenv: true}, `\$2b\$14\$tbKhXv9M/T6SjWipPnUkyuIjpp0tM9p4RRwKcBZmpCEuJX02uQM7.`},
		{"unflagged", bundle.Secret{Ref: "MULTILINE"}, multiline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.secret.Provider = "op"
			got, err := render([]bundle.Part{{Secret: &tc.secret}}, values)
			if err != nil || string(got) != tc.want {
				t.Errorf("render = %q, %v, want %q", got, err, tc.want)
			}
		})
	}

	d := &Deployer{Secrets: secrets.Providers{"op": &fakeSecrets{values: map[string]string{"MULTILINE": multiline}}}}
	_, err := d.Materialize(context.Background(), []*bundle.Bundle{{Files: []bundle.File{{Path: "/opt/lego/dns.env",
		Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "op", Ref: "MULTILINE", Dotenv: true}}}}}}})
	if err == nil || !strings.Contains(err.Error(), "/opt/lego/dns.env: ") || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "evil") {
		t.Errorf("Materialize: err = %v, want one naming the file and not the value", err)
	}
}

// TestRenderBytes renders bytes that aren't UTF-8, such as a TPM key's
// blobs, unchanged after the bundle's trip through JSON.
func TestRenderBytes(t *testing.T) {
	blob := []byte{0x00, 0x20, 0xde, 0xad, 0xbe, 0xef, 0xff}
	j, err := json.Marshal([]bundle.Part{bundle.Bytes(blob)})
	if err != nil {
		t.Fatal(err)
	}
	var parts []bundle.Part
	if err := json.Unmarshal(j, &parts); err != nil {
		t.Fatal(err)
	}
	got, err := render(parts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, blob) {
		t.Errorf("render = %x, want %x", got, blob)
	}
}

func TestStatus(t *testing.T) {
	h := newHarness(t)
	h.b.Scope = wire.ScopeHost
	h.apply()
	// The firewall's rules are gone: its status fails.
	if err := os.WriteFile(filepath.Join(h.root, "/etc/init.d/S15firewall"), []byte("#!/bin/sh\n[ \"$1\" != status ]\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	s, _ := h.session()
	statuses, err := s.Status(context.Background(), []string{wire.ScopeHost, "svc"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, st := range statuses {
		PrintStatus(&out, "test", st, false, false)
	}
	want := "test: 1 of 2 units not active\n" +
		"  ✗ S15firewall                          inactive\n" +
		"svc on test: never applied\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestPrintStatusAll(t *testing.T) {
	user := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	st := &wire.Status{Scope: "svc", Applied: time.Unix(1, 0), Units: []wire.UnitStatus{
		{Name: "svc-pod.service", Manager: user, Active: "active", Sub: "running"},
		{Name: "app.service", Manager: user, Active: "failed", Sub: "failed", Undeclared: true},
	}, Errors: []string{"systemd manager of svc: boom"}}
	var out bytes.Buffer
	PrintStatus(&out, "pi01", st, true, false)
	want := "svc on pi01: 1 of 2 units not active\n" +
		"  ✓ svc-pod.service                      active (running)\n" +
		"  ✗ app.service                          failed\n" +
		"  ! systemd manager of svc: boom\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

// A manifest written before scopes recorded their apply time has units for a
// scope it has no time for.
func TestPrintStatusWithoutApplyTime(t *testing.T) {
	initd := bundle.Manager{Init: bundle.InitD}
	st := &wire.Status{Scope: wire.ScopeHost, Units: []wire.UnitStatus{{Name: "S99tool", Manager: initd, Active: "active"}}}
	var out bytes.Buffer
	PrintStatus(&out, "console", st, false, false)
	if want := "console: 1 units active\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestRestart(t *testing.T) {
	h := newHarness(t)
	h.b.Scope = wire.ScopeHost
	h.b.Units[0].Main = true
	h.apply()
	h.units()

	s, _ := h.session()
	if err := s.Restart(context.Background(), []string{wire.ScopeHost}); err != nil {
		t.Fatal(err)
	}
	if got := h.units(); got != "S99tool restart" {
		t.Errorf("units = %q, want S99tool restart", got)
	}
}

func TestStop(t *testing.T) {
	h := newHarness(t)
	h.b.Units[0].Main = true
	h.apply()
	h.units()

	s, _ := h.session()
	if err := s.Stop(context.Background(), []string{wire.ScopeHost}); err != nil {
		t.Fatal(err)
	}
	if got := h.units(); got != "S99tool stop" {
		t.Errorf("units = %q, want S99tool stop", got)
	}
}

// An empty bundle stops a scope's units and deletes its files, and the scope
// is no longer applied: what hl remove sends.
func TestEmptyBundleRemovesScope(t *testing.T) {
	h := newHarness(t)
	h.b.Scope = "tool"
	h.apply()
	h.units()

	h.b = &bundle.Bundle{Host: h.b.Host, Scope: h.b.Scope, Platform: h.b.Platform}
	rep := h.plan()
	if writes(rep) != 5 {
		t.Errorf("plan = %+v, want 5 removals", rep.Changes)
	}
	rep = h.apply()
	if writes(rep) != 5 {
		t.Errorf("apply = %+v, want 5 removals", rep.Changes)
	}
	if got, want := h.units(), "S99tool stop\nS15firewall stop"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(h.root, "/opt/tool/tool.conf")); !os.IsNotExist(err) {
		t.Errorf("tool.conf is still there: %v", err)
	}

	s, _ := h.session()
	statuses, err := s.Status(context.Background(), []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	if st := statuses[0]; !st.Applied.IsZero() || len(st.Units) != 0 {
		t.Errorf("status = %+v, want never applied", st)
	}
}

// A bundle holding its main units leaves them stopped, and a unit run with
// them stopped starts them after: what hl move does on the new host.
func TestHoldMainThenRunStopped(t *testing.T) {
	h := newHarness(t)
	h.b.Scope = "tool"
	h.b.Units[0].Main = true
	restore := h.b.Files[3]
	restore.Path, restore.Unit = "/etc/init.d/S50restore", ""
	restore.Parts = []bundle.Part{bundle.Text(fmt.Sprintf("#!/bin/sh\necho \"S50restore $1\" >> %s/units.log\n", h.root))}
	h.b.Files = append(h.b.Files, restore)

	s, m := h.session()
	m.Resolved.HoldMain = true
	ms := []*Materialized{m}
	obs, err := s.Observe(context.Background(), ms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(context.Background(), ms, obs); err != nil {
		t.Fatal(err)
	}
	if got := h.units(); got != "S15firewall start" {
		t.Errorf("units = %q, want S15firewall start", got)
	}

	r := wire.StoppedRun{Scope: "tool", Unit: bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50restore"}}
	if err := s.RunStopped(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got, want := h.units(), "S99tool stop\nS50restore start\nS99tool start"; got != want {
		t.Errorf("units = %q, want %q", got, want)
	}
}

// A reply that isn't one result for each bundle or scope is an error naming
// the host: callers index the results without checking their number.
func TestWrongReplies(t *testing.T) {
	const host = "pi01.example"
	for _, call := range []struct {
		name, few, many, invalid string
		run                      func(*Session) error
	}{
		{"Plan", "0 reports for 1 bundles", "2 reports for 1 bundles", "decoding the reports: ", func(s *Session) error {
			_, err := s.Plan(t.Context(), []*Materialized{{Resolved: &wire.Resolved{}}})
			return err
		}},
		{"Status", "0 statuses for 1 scopes", "2 statuses for 1 scopes", "decoding the output of hl-agent status: ", func(s *Session) error {
			_, err := s.Status(t.Context(), []string{"svc"})
			return err
		}},
	} {
		for _, tc := range []struct{ name, reply, want string }{
			{"too few", "[]", call.few},
			{"too many", "[{},{}]", call.many},
			{"invalid JSON", "{", call.invalid},
		} {
			t.Run(call.name+"/"+tc.name, func(t *testing.T) {
				s := &Session{conn: &scriptedConn{replies: []string{tc.reply}}, host: host, exe: "hl-agent", asRoot: func(c string) string { return c }}
				err := call.run(s)
				if want := host + ": " + tc.want; err == nil || !strings.HasPrefix(err.Error(), want) {
					t.Errorf("err = %v, want %q", err, want)
				}
			})
		}
	}
}

func TestPaintDiff(t *testing.T) {
	got := paintDiff(Diff("a\nb\nc\n", "a\nB\nc\n"))
	want := "  a\n\x1b[31m- b\x1b[0m\n\x1b[32m+ B\x1b[0m\n  c\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestPrintNamesScope(t *testing.T) {
	changes := []wire.Change{{Kind: wire.Create, Path: "/a"}}
	for _, tc := range []struct {
		rep  wire.Report
		want string
	}{
		{wire.Report{Scope: wire.ScopeHost}, "pi01: no changes\n"},
		{wire.Report{Scope: "jellyfin"}, "jellyfin on pi01: no changes\n"},
		{wire.Report{Scope: wire.ScopeHost, Changes: changes}, "pi01: 1 changes, 0 unit actions applied\n  + create  /a\n"},
		{wire.Report{Scope: "jellyfin", Changes: changes}, "jellyfin on pi01: 1 changes, 0 unit actions applied\n  + create  /a\n"},
	} {
		var out bytes.Buffer
		Print(&out, "pi01", nil, &tc.rep, false)
		if out.String() != tc.want {
			t.Errorf("output = %q, want %q", out.String(), tc.want)
		}
	}
}

func TestPrintColors(t *testing.T) {
	rep := &wire.Report{Scope: wire.ScopeHost, Changes: []wire.Change{
		{Kind: wire.Create, Path: "/a"},
		{Kind: wire.Remove, Path: "/b"},
		{Kind: wire.Adopt, Path: "/c"},
		{Kind: wire.Record, Path: "/d"},
	}}
	var out bytes.Buffer
	Print(&out, "test", nil, rep, true)
	for _, want := range []string{
		"test: 2 changes, 0 unit actions applied (1 files adopted) (1 files recorded)\n",
		"\x1b[32m  + create  /a\x1b[0m\n",
		"\x1b[31m  - remove  /b\x1b[0m\n",
		"\n  = adopt   /c\n",
		"\n  = record  /d\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%q", want, out.String())
		}
	}
}

// An agent stopping for a reboot is ErrReboot, not a failure; another exit
// status stays the agent's error.
func TestApplyReboot(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{{bundle.ExitReboot, ErrReboot}, {1, nil}} {
		s := &Session{conn: transport.Local{}, host: "test", exe: fmt.Sprintf("exit %d;", tc.status), asRoot: func(c string) string { return c }}
		_, err := s.Apply(context.Background(), nil, &wire.Observed{})
		switch {
		case tc.want != nil && !errors.Is(err, tc.want):
			t.Errorf("exit %d: err = %v, want %v", tc.status, err, tc.want)
		case tc.want == nil && (err == nil || errors.Is(err, ErrReboot)):
			t.Errorf("exit %d: err = %v, want the agent's failure", tc.status, err)
		}
	}
}

// The agent's own exit status tells hl that the host needs a reboot.
func TestAgentExitsForReboot(t *testing.T) {
	h := newHarness(t)
	h.b.Platform.Packages = bundle.Transactional
	h.b.Packages = []string{"made-up"}
	if err := os.MkdirAll(filepath.Join(h.root, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A snapshot already waiting for a reboot stops the agent before it runs
	// transactional-update.
	if err := os.WriteFile(filepath.Join(h.root, "run", "reboot-needed"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// An rpm that lists no installed packages.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rpm"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	s, m := h.session()
	ms := []*Materialized{m}
	obs, err := s.Observe(context.Background(), ms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(context.Background(), ms, obs); !errors.Is(err, ErrReboot) {
		t.Errorf("apply = %v, want ErrReboot", err)
	}
}

// The real agent exits with status 1 when a unit fails, and still reports what
// it changed.
func TestAgentExitsForFailedUnit(t *testing.T) {
	h := newHarness(t)
	h.b.Files[3].Parts = []bundle.Part{bundle.Text("#!/bin/sh\nexit 1\n")} // S99tool

	s, m := h.session()
	ms := []*Materialized{m}
	obs, err := s.Observe(context.Background(), ms)
	if err != nil {
		t.Fatal(err)
	}
	reps, err := s.Apply(context.Background(), ms, obs)
	if got := exitStatus(err); got != 1 {
		t.Errorf("apply = %v, with exit status %d, want 1", err, got)
	}
	if len(reps) != 1 || writes(reps[0]) != 6 {
		t.Errorf("reports = %+v, want one with 6 writes", reps)
	}
}

// applyConn is a host whose agent keeps what the last apply sent it, and
// changes nothing.
type applyConn struct {
	bundles []*wire.Resolved
	blobs   []sentBlob
}

type sentBlob struct{ sha256, data string }

func (c *applyConn) Run(_ context.Context, _ string, stdin io.Reader, stdout, _ io.Writer) error {
	bundles, r, err := wire.ReadApply(stdin)
	if err != nil {
		return err
	}
	c.bundles, c.blobs = bundles, nil
	for {
		sha, blob, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		data, err := io.ReadAll(blob)
		if err != nil {
			return err
		}
		c.blobs = append(c.blobs, sentBlob{sha, string(data)})
	}
	reps := make([]wire.Report, len(bundles))
	for i, b := range bundles {
		reps[i].Scope = b.Scope
	}
	return json.NewEncoder(stdout).Encode(reps)
}

func (*applyConn) Close() error { return nil }

// Every apply sends the podman secrets' values, since Observe doesn't cover
// them, each once however many secrets and bundles share it.
func TestApplySendsPodmanSecrets(t *testing.T) {
	d := &Deployer{Secrets: secrets.Providers{"op": &fakeSecrets{values: map[string]string{"DB": "hunter2", "OIDC": "s3cret"}}}}
	parts := func(ref string) []bundle.Part {
		return []bundle.Part{bundle.Text("key="), {Secret: &bundle.Secret{Provider: "op", Ref: ref}}}
	}
	ms, err := d.Materialize(t.Context(), []*bundle.Bundle{
		{Scope: "svc", Secrets: []bundle.PodmanSecret{
			{User: "svc", Name: "svc-db", Unit: "svc-db.service", Parts: parts("DB")},
			{User: "svc", Name: "svc-oidc", Unit: "svc-app.service", Parts: parts("OIDC")},
			{User: "svc", Name: "svc-app-db", Unit: "svc-app.service", Parts: parts("DB")},
		}},
		{Scope: "backup", Secrets: []bundle.PodmanSecret{
			{User: "backup", Name: "backup-db", Unit: "backup.service", Parts: parts("DB")},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn := &applyConn{}
	s := &Session{conn: conn, host: "test", exe: "hl-agent", asRoot: func(c string) string { return c }}
	if _, err := s.Apply(t.Context(), ms, &wire.Observed{}); err != nil {
		t.Fatal(err)
	}

	sum := func(v string) string {
		h := sha256.Sum256([]byte(v))
		return hex.EncodeToString(h[:])
	}
	db, oidc := sentBlob{sum("key=hunter2"), "key=hunter2"}, sentBlob{sum("key=s3cret"), "key=s3cret"}
	if want := []sentBlob{db, oidc}; !slices.Equal(conn.blobs, want) {
		t.Errorf("blobs = %q, want %q", conn.blobs, want)
	}
	want := [][]wire.ResolvedSecret{
		{
			{User: "svc", Name: "svc-db", Unit: "svc-db.service", SHA256: db.sha256},
			{User: "svc", Name: "svc-oidc", Unit: "svc-app.service", SHA256: oidc.sha256},
			{User: "svc", Name: "svc-app-db", Unit: "svc-app.service", SHA256: db.sha256},
		},
		{{User: "backup", Name: "backup-db", Unit: "backup.service", SHA256: db.sha256}},
	}
	if len(conn.bundles) != len(want) {
		t.Fatalf("the host received %d bundles, want %d", len(conn.bundles), len(want))
	}
	for i, b := range conn.bundles {
		if !slices.Equal(b.Secrets, want[i]) {
			t.Errorf("%s's secrets = %+v, want %+v", b.Scope, b.Secrets, want[i])
		}
	}
}

// The agent deletes the VLAN interfaces a file no longer defines, so it has to
// be told which ones it does.
func TestMaterializeKeepsInterfaces(t *testing.T) {
	want := []string{"eth0.10", "eth0.20"}
	ms, err := new(Deployer).Materialize(t.Context(), []*bundle.Bundle{{Scope: wire.ScopeHost, Files: []bundle.File{
		{Path: "/etc/netplan/60-vlans.yaml", Interfaces: want, Parts: []bundle.Part{bundle.Text("network:\n")}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ms[0].Resolved.Files[0].Interfaces; !slices.Equal(got, want) {
		t.Errorf("interfaces = %q, want %q", got, want)
	}
}

// A podman secret that can't be materialized is an error that shows no value,
// neither its own nor another's. One its provider doesn't resolve names only
// the provider's reference, as for a file.
func TestPodmanSecretErrors(t *testing.T) {
	values := map[string]string{"GOOD": "s3cret", "MULTILINE": "hunter2\nevil", "EMPTY": ""}
	for _, tc := range []struct{ name, ref, want string }{
		{"line break", "MULTILINE", "podman secret svc-oidc: secret op MULTILINE: the value holds a line break"},
		{"missing", "MISSING", "no secret MISSING"},
		{"empty", "EMPTY", "resolving secrets: [op EMPTY] are empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Deployer{Secrets: secrets.Providers{"op": &fakeSecrets{values: values}}}
			_, err := d.Materialize(t.Context(), []*bundle.Bundle{{Secrets: []bundle.PodmanSecret{
				{User: "svc", Name: "svc-oidc", Unit: "svc.service", Parts: []bundle.Part{
					{Secret: &bundle.Secret{Provider: "op", Ref: "GOOD", Dotenv: true}},
					{Secret: &bundle.Secret{Provider: "op", Ref: tc.ref, Dotenv: true}},
				}},
			}}})
			if err == nil || err.Error() != tc.want {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// A move prepares the new host with the bundle's packages alone, marked so
// that the agent doesn't take the rest for removed.
func TestPackagesOnly(t *testing.T) {
	systemd := bundle.Manager{Init: bundle.Systemd}
	b := &bundle.Bundle{
		Host:       "test",
		Scope:      "svc",
		Platform:   bundle.Platform{Arch: "amd64", StateDir: "/var/lib/hl", Init: bundle.Systemd, Sudo: true},
		Packages:   []string{"podman", "nftables"},
		Users:      []bundle.User{{Name: "svc", UID: 2000, GID: 2000, Home: "/var/lib/svc"}},
		Dirs:       []bundle.Dir{{Path: "/etc/svc", Owner: "root:root", Mode: 0o755}},
		Files:      []bundle.File{{Path: "/etc/svc/conf", Owner: "root:root", Mode: 0o644, Parts: []bundle.Part{bundle.Text("a=1\n")}}},
		Secrets:    []bundle.PodmanSecret{{User: "svc", Name: "svc-db", Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "op", Ref: "DB"}}}}},
		Units:      []bundle.Unit{{Manager: systemd, Name: "svc.service", OnChange: bundle.Restart, Main: true}},
		Requires:   []bundle.Requirement{{Program: "podman", MinVersion: "5.7.0"}},
		PublicKeys: []bundle.PublicKey{{Name: "wg", Kind: bundle.WireGuard, Path: "/etc/svc/wg.key"}},
	}
	m := PackagesOnly(b)
	want := &wire.Resolved{Host: b.Host, Scope: b.Scope, Platform: b.Platform, Packages: b.Packages, PackagesOnly: true}
	if !reflect.DeepEqual(m.Resolved, want) {
		t.Errorf("resolved:\n got %+v\nwant %+v", m.Resolved, want)
	}
	if len(m.blobs) != 0 {
		t.Errorf("%d blobs, want none", len(m.blobs))
	}
}

// replyConn is a host whose agent answers a command with reply, and records
// the command and its input.
type replyConn struct {
	reply, cmd string
	stdin      []byte
}

func (c *replyConn) Run(_ context.Context, cmd string, stdin io.Reader, stdout, _ io.Writer) error {
	c.cmd = cmd
	var err error
	if c.stdin, err = io.ReadAll(stdin); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, c.reply)
	return err
}

func (*replyConn) Close() error { return nil }

func TestDevID(t *testing.T) {
	want := &devid.Credential{Certificate: []byte("cert"), Public: []byte("public"), Private: []byte("private")}
	reply, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	conn := &replyConn{reply: string(reply)}
	s := &Session{conn: conn, host: "test", exe: "hl-agent", asRoot: func(c string) string { return c }}
	req := devid.Request{CommonName: "test.example", X509Pop: true}
	got, err := s.DevID(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conn.cmd != "hl-agent devid" {
		t.Errorf("command = %q, want hl-agent devid", conn.cmd)
	}
	var sent devid.Request
	if err := json.Unmarshal(conn.stdin, &sent); err != nil {
		t.Fatalf("decoding the request %q: %v", conn.stdin, err)
	}
	if sent != req {
		t.Errorf("request = %+v, want %+v", sent, req)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("credential = %+v, want %+v", got, want)
	}
}

func TestPrintStatusColor(t *testing.T) {
	st := &wire.Status{Scope: "svc", Applied: time.Unix(1, 0), Units: []wire.UnitStatus{
		{Name: "svc-pod.service", Active: "active"},
		{Name: "app.service", Active: "failed"},
	}, Errors: []string{"boom"}}
	var out bytes.Buffer
	PrintStatus(&out, "pi01", st, true, true)
	want := "svc on pi01: 1 of 2 units not active\n" +
		"  \x1b[32m✓\x1b[0m svc-pod.service                      active\n" +
		"  \x1b[31m✗\x1b[0m app.service                          failed\n" +
		"  \x1b[31m!\x1b[0m boom\n"
	if out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestAgentLink(t *testing.T) {
	h := newHarness(t)
	h.plan()
	link := filepath.Join(h.root, "state", "bin", "hl-agent")
	if got, err := os.Readlink(link); err != nil || got != "hl-agent-"+agentBinary.SHA256 {
		t.Errorf("hl-agent links to %q (%v), want hl-agent-%s", got, err, agentBinary.SHA256)
	}

	// An agent installed before the link: connecting again adds it.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	h.plan()
	if got, err := os.Readlink(link); err != nil || got != "hl-agent-"+agentBinary.SHA256 {
		t.Errorf("after the link's removal, hl-agent links to %q (%v)", got, err)
	}
}

func TestChanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		rep  wire.Report
		want bool
	}{
		{"nothing", wire.Report{}, false},
		// Every apply starts its units: that alone changes nothing.
		{"starts only", wire.Report{Actions: []wire.Action{{Unit: "a.service", Verb: "start"}}}, false},
		// Starting a failed unit does.
		{"start of a failed unit", wire.Report{Actions: []wire.Action{{Unit: "a.service", Verb: "start", Reason: "failed"}}}, true},
		{"restart", wire.Report{Actions: []wire.Action{{Unit: "a.service", Verb: "restart"}}}, true},
		{"write", wire.Report{Changes: []wire.Change{{Kind: wire.Update, Path: "/etc/a"}}}, true},
		// Recording a file changes the agent's manifest.
		{"record", wire.Report{Changes: []wire.Change{{Kind: wire.Record, Path: "/etc/a"}}}, true},
	} {
		if got := Changed(&tc.rep); got != tc.want {
			t.Errorf("%s: Changed = %v, want %v", tc.name, got, tc.want)
		}
	}
}
