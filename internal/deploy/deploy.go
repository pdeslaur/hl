// Package deploy drives one host: it resolves a bundle's secrets and
// artifacts, installs the agent, and runs it to plan or apply.
package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agentbin"
	"github.com/pdeslaur/hl/internal/artifact"
	"github.com/pdeslaur/hl/internal/console"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/dotenv"
	"github.com/pdeslaur/hl/internal/secrets"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/internal/wire"
)

// Deployer plans and applies bundles.
type Deployer struct {
	Secrets  secrets.Providers
	HTTP     *http.Client
	CacheDir string
	// Agent returns the agent binary for a GOARCH.
	Agent func(arch string) (agentbin.Binary, error)
	// Root is passed to the agent as --root and prefixes its state directory.
	// Empty on real hosts.
	Root string
}

// Materialized is a bundle with its secrets and artifacts resolved.
type Materialized struct {
	Resolved *wire.Resolved
	blobs    map[string]wire.Blob
	// text holds the contents of files that aren't artifacts, for diffs:
	// redacted if they're sensitive.
	text map[string][]byte
}

// Materialize resolves the secrets of every bundle with one call and fetches
// their artifacts.
func (d *Deployer) Materialize(ctx context.Context, bundles []*bundle.Bundle) ([]*Materialized, error) {
	values, err := d.resolveSecrets(ctx, bundles)
	if err != nil {
		return nil, err
	}
	ms := make([]*Materialized, len(bundles))
	for i, b := range bundles {
		if ms[i], err = d.materialize(ctx, b, values); err != nil {
			return nil, err
		}
	}
	return ms, nil
}

// PackagesOnly returns a bundle that installs b's packages and nothing else,
// with no secrets to resolve.
func PackagesOnly(b *bundle.Bundle) *Materialized {
	return &Materialized{Resolved: &wire.Resolved{
		Host:         b.Host,
		Scope:        b.Scope,
		Platform:     b.Platform,
		Packages:     b.Packages,
		PackagesOnly: true,
	}}
}

func (d *Deployer) materialize(ctx context.Context, b *bundle.Bundle, values map[secrets.Ref]string) (*Materialized, error) {

	m := &Materialized{
		Resolved: &wire.Resolved{
			Host:       b.Host,
			Scope:      b.Scope,
			Platform:   b.Platform,
			Packages:   b.Packages,
			Users:      b.Users,
			Dirs:       b.Dirs,
			Units:      b.Units,
			Requires:   b.Requires,
			PublicKeys: b.PublicKeys,
		},
		blobs: map[string]wire.Blob{},
		text:  map[string][]byte{},
	}
	for _, f := range b.Files {
		rf := wire.ResolvedFile{Path: f.Path, Owner: f.Owner, Mode: f.Mode, Unit: f.Unit, Reloads: f.Reloads, Trigger: f.Trigger, Sensitive: f.Sensitive()}
		var blob wire.Blob
		if f.Artifact != nil {
			local, err := artifact.Fetch(ctx, d.HTTP, d.CacheDir, *f.Artifact)
			if err != nil {
				return nil, err
			}
			if blob, err = fileBlob(local); err != nil {
				return nil, err
			}
		} else {
			data, err := render(f.Parts, values)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			blob = bytesBlob(data)
			if rf.Sensitive {
				rf.Redacted = f.Redacted()
				m.text[f.Path] = []byte(rf.Redacted)
			} else {
				m.text[f.Path] = data
			}
		}
		rf.SHA256, rf.Size = blob.SHA256, blob.Size
		m.blobs[blob.SHA256] = blob
		m.Resolved.Files = append(m.Resolved.Files, rf)
	}
	for _, ps := range b.Secrets {
		data, err := render(ps.Parts, values)
		if err != nil {
			return nil, fmt.Errorf("podman secret %s: %w", ps.Name, err)
		}
		blob := bytesBlob(data)
		m.blobs[blob.SHA256] = blob
		m.Resolved.Secrets = append(m.Resolved.Secrets, wire.ResolvedSecret{
			User: ps.User, Name: ps.Name, Unit: ps.Unit, SHA256: blob.SHA256, Size: blob.Size,
		})
	}
	return m, nil
}

func (d *Deployer) resolveSecrets(ctx context.Context, bundles []*bundle.Bundle) (map[secrets.Ref]string, error) {
	seen := map[secrets.Ref]bool{}
	var refs []secrets.Ref
	add := func(parts []bundle.Part) {
		for _, p := range parts {
			if p.Secret == nil {
				continue
			}
			if r := ref(p.Secret); !seen[r] {
				seen[r] = true
				refs = append(refs, r)
			}
		}
	}
	for _, b := range bundles {
		for _, f := range b.Files {
			add(f.Parts)
		}
		for _, ps := range b.Secrets {
			add(ps.Parts)
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	clog.FromContext(ctx).Debug("resolving secrets", "count", len(refs))
	return d.Secrets.ResolveAll(ctx, refs)
}

// ref names a bundle secret for its provider.
func ref(s *bundle.Secret) secrets.Ref {
	return secrets.Ref{Provider: s.Provider, Ref: s.Ref}
}

func render(parts []bundle.Part, values map[secrets.Ref]string) ([]byte, error) {
	// Each bcrypt hash takes about a second, and a config may hold dozens.
	out := make([]string, len(parts))
	var wg sync.WaitGroup
	for i, p := range parts {
		if p.Secret == nil {
			out[i] = p.Text + string(p.Data)
			continue
		}
		v, ok := values[ref(p.Secret)]
		if !ok {
			return nil, fmt.Errorf("secret %s %s was not resolved", p.Secret.Provider, p.Secret.Ref)
		}
		switch {
		case p.Secret.Bcrypt:
			wg.Go(func() { out[i] = secrets.Bcrypt(v, p.Secret.HMAC) })
		case p.Secret.HMAC != "":
			out[i] = secrets.HMAC(v, p.Secret.HMAC)
		default:
			out[i] = v
		}
	}
	wg.Wait()
	for i, p := range parts {
		if p.Secret == nil || !p.Secret.Dotenv {
			continue
		}
		var err error
		if out[i], err = dotenv.Quote(out[i]); err != nil {
			return nil, fmt.Errorf("secret %s %s: %w", p.Secret.Provider, p.Secret.Ref, err)
		}
	}
	return []byte(strings.Join(out, "")), nil
}

func bytesBlob(data []byte) wire.Blob {
	h := sha256.Sum256(data)
	return wire.Blob{
		SHA256: hex.EncodeToString(h[:]),
		Size:   int64(len(data)),
		Open:   func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil },
	}
}

func fileBlob(p string) (wire.Blob, error) {
	f, err := os.Open(p)
	if err != nil {
		return wire.Blob{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return wire.Blob{}, err
	}
	return wire.Blob{
		SHA256: hex.EncodeToString(h.Sum(nil)),
		Size:   n,
		Open:   func() (io.ReadCloser, error) { return os.Open(p) },
	}, nil
}

// unames maps GOARCH to what `uname -m` prints for it.
var unames = map[string][]string{
	"arm":   {"armv7l"},
	"arm64": {"aarch64"},
	"amd64": {"x86_64"},
}

// Session is an agent installed on a connected host.
type Session struct {
	d      *Deployer
	conn   transport.Conn
	host   string
	exe    string   // quoted path of the agent
	flags  []string // flags every agent command takes
	asRoot func(string) string
}

// command returns the shell command running an agent subcommand as root.
func (s *Session) command(sub string, extra ...string) string {
	args := append([]string{s.exe, sub}, s.flags...)
	return s.asRoot(strings.Join(append(args, extra...), " "))
}

// Connect installs or upgrades the agent on the host behind conn. This is
// always the first exchange: the agent isn't managed state, so plan installs
// it too. <state>/bin/hl-agent links to it, a path units running the agent
// keep across upgrades (AgentLink).
func (d *Deployer) Connect(ctx context.Context, conn transport.Conn, host string, p bundle.Platform) (*Session, error) {
	bin, err := d.Agent(p.Arch)
	if err != nil {
		return nil, err
	}
	root := d.Root
	if root == "" {
		root = "/"
	}
	dir := path.Join(root, p.StateDir, "bin")
	exe := path.Join(dir, "hl-agent-"+bin.SHA256)
	log := clog.FromContext(ctx).With("host", host)

	asRoot := func(cmd string) string {
		if p.Sudo {
			return "sudo -n sh -c " + transport.Quote(cmd)
		}
		return cmd
	}

	var out bytes.Buffer
	// The state directory is only readable by root.
	// Installed is the binary and the link to it: an agent from before the link
	// is installed again, which adds it. The hash catches a truncated binary.
	sum := transport.Quote(bin.SHA256 + "  -")
	check := asRoot(fmt.Sprintf("uname -m; if [ -x %[1]s ] && [ \"$(sha256sum < %[1]s)\" = %[2]s ] && [ \"$(readlink %[3]s)\" = %[4]s ]; then echo installed; fi",
		transport.Quote(exe), sum, transport.Quote(path.Join(root, p.AgentLink())), transport.Quote(path.Base(exe))))
	if err := conn.Run(ctx, check, nil, &out, relay(ctx, host)); err != nil {
		return nil, fmt.Errorf("%s: checking the agent: %w", host, err)
	}
	lines := strings.Fields(out.String())
	// Under a Root, the agent is a local build for tests, not the host's.
	if d.Root == "" {
		if len(lines) == 0 || !slices.Contains(unames[p.Arch], lines[0]) {
			return nil, fmt.Errorf("%s: machine is %q, want %v for %s", host, strings.Join(lines, " "), unames[p.Arch], p.Arch)
		}
	}

	if !slices.Contains(lines, "installed") {
		log.Info("installing agent", "sha256", bin.SHA256[:12], "bytes", len(bin.Data))
		q := transport.Quote
		// A dropped connection ends cat's input as a whole upload does: only the
		// hash tells them apart.
		install := fmt.Sprintf(`set -e
mkdir -p %[1]s
cat > %[2]s.tmp
[ "$(sha256sum < %[2]s.tmp)" = %[5]s ] || { rm -f %[2]s.tmp; echo "the agent's upload was cut short" >&2; exit 1; }
chmod 755 %[2]s.tmp
mv %[2]s.tmp %[2]s
ln -sfn %[3]s %[4]s
for f in %[1]s/hl-agent-*; do [ "$f" = %[2]s ] || rm -f "$f"; done`, q(dir), q(exe), q(path.Base(exe)), q(path.Join(root, p.AgentLink())), sum)
		start := time.Now()
		upload, done := console.Upload(log, "uploading agent", bytes.NewReader(bin.Data), int64(len(bin.Data)))
		err := conn.Run(ctx, asRoot(install), upload, io.Discard, relay(ctx, host))
		done()
		if err != nil {
			return nil, fmt.Errorf("%s: installing the agent: %w", host, err)
		}
		log.Info("installed agent", "took", time.Since(start).Round(time.Second))
	}

	flags := []string{"--state", transport.Quote(p.StateDir)}
	if d.Root != "" {
		flags = append(flags, "--root", transport.Quote(d.Root))
	}
	return &Session{d: d, conn: conn, host: host, exe: transport.Quote(exe), flags: flags, asRoot: asRoot}, nil
}

// Observe runs `hl-agent manifest` once for the paths of every bundle.
func (s *Session) Observe(ctx context.Context, ms []*Materialized) (*wire.Observed, error) {
	paths := []string{}
	for _, m := range ms {
		for _, f := range m.Resolved.Files {
			paths = append(paths, f.Path)
		}
	}
	var obs wire.Observed
	if err := s.call(ctx, "manifest", paths, &obs); err != nil {
		return nil, err
	}
	return &obs, nil
}

// Plan reports what Apply would change, without changing anything, with one
// exchange for every bundle.
func (s *Session) Plan(ctx context.Context, ms []*Materialized) ([]*wire.Report, error) {
	return s.apply(ctx, ms, nil, true)
}

// Apply applies every bundle in one exchange, sending only the files whose
// contents differ from obs, which Observe returned for the same bundles.
func (s *Session) Apply(ctx context.Context, ms []*Materialized, obs *wire.Observed) ([]*wire.Report, error) {
	var blobs []wire.Blob
	sent := map[string]bool{}
	for _, m := range ms {
		for _, f := range m.Resolved.Files {
			if obs.Files[f.Path].SHA256 == f.SHA256 || sent[f.SHA256] {
				continue
			}
			sent[f.SHA256] = true
			blobs = append(blobs, m.blobs[f.SHA256])
		}
		// The manifest exchange doesn't observe podman secrets, which are small:
		// their values are always sent.
		for _, ps := range m.Resolved.Secrets {
			if !sent[ps.SHA256] {
				sent[ps.SHA256] = true
				blobs = append(blobs, m.blobs[ps.SHA256])
			}
		}
	}
	return s.apply(ctx, ms, blobs, false)
}

func (s *Session) apply(ctx context.Context, ms []*Materialized, blobs []wire.Blob, dryRun bool) ([]*wire.Report, error) {
	cmd := s.command("apply")
	if dryRun {
		cmd = s.command("apply", "--dry-run")
	}
	bundles := make([]*wire.Resolved, len(ms))
	for i, m := range ms {
		bundles[i] = m.Resolved
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(wire.WriteApply(pw, bundles, blobs)) }()
	defer pr.Close()

	var out bytes.Buffer
	runErr := s.conn.Run(ctx, cmd, pr, &out, relay(ctx, s.host))
	var reps []*wire.Report
	if out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &reps); err != nil {
			return nil, fmt.Errorf("%s: decoding the reports: %w", s.host, err)
		}
		if len(reps) != len(ms) {
			return nil, fmt.Errorf("%s: %d reports for %d bundles", s.host, len(reps), len(ms))
		}
	}
	if exitStatus(runErr) == bundle.ExitReboot {
		return reps, fmt.Errorf("%s: %w", s.host, ErrReboot)
	}
	if runErr != nil {
		return reps, fmt.Errorf("%s: hl-agent apply: %w", s.host, runErr)
	}
	return reps, nil
}

// ErrReboot is an apply that installed packages into a snapshot the host
// boots into next, and stopped there: applying again after a reboot goes on.
var ErrReboot = errors.New("the host needs a reboot to finish installing packages")

// exitStatus returns the remote command's exit status, or -1 when err isn't
// one: SSH reports it with ExitStatus, a local command with ExitCode.
func exitStatus(err error) int {
	var remote interface{ ExitStatus() int }
	if errors.As(err, &remote) {
		return remote.ExitStatus()
	}
	var local interface{ ExitCode() int }
	if errors.As(err, &local) {
		return local.ExitCode()
	}
	return -1
}

// Status reports the state of the units each scope last applied.
func (s *Session) Status(ctx context.Context, scopes []string) ([]*wire.Status, error) {
	var statuses []*wire.Status
	if err := s.call(ctx, "status", scopes, &statuses); err != nil {
		return nil, err
	}
	if len(statuses) != len(scopes) {
		return nil, fmt.Errorf("%s: %d statuses for %d scopes", s.host, len(statuses), len(scopes))
	}
	return statuses, nil
}

// Restart restarts the main units each scope last applied.
func (s *Session) Restart(ctx context.Context, scopes []string) error {
	return s.call(ctx, "restart", scopes, nil)
}

// Stop stops each scope's main units until they are restarted.
func (s *Session) Stop(ctx context.Context, scopes []string) error {
	return s.call(ctx, "stop", scopes, nil)
}

// RunStopped runs a unit with its scope's main units stopped.
func (s *Session) RunStopped(ctx context.Context, r wire.StoppedRun) error {
	return s.call(ctx, "run-stopped", r, nil)
}

// DevID makes a DevID key in the host's TPM and returns it with the
// certificate the key signed for itself.
func (s *Session) DevID(ctx context.Context, r devid.Request) (*devid.Credential, error) {
	var c devid.Credential
	if err := s.call(ctx, "devid", r, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// call runs the agent's sub command with in, encoded as JSON, on its standard
// input, and decodes its standard output into out, unless out is nil.
func (s *Session) call(ctx context.Context, sub string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	var stdout bytes.Buffer
	if err := s.conn.Run(ctx, s.command(sub), bytes.NewReader(data), &stdout, relay(ctx, s.host)); err != nil {
		return fmt.Errorf("%s: hl-agent %s: %w", s.host, sub, err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("%s: decoding the output of hl-agent %s: %w", s.host, sub, err)
	}
	return nil
}
