package compile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// examples are the example labs under examples/ that compile today, verified
// to load and compile without maintaining duplicate golden trees for each one.
var examples = []string{
	"01-one-service",
	"02-https-and-backups",
	"03-two-hosts-vlans",
	"04-identity",
	"05-edge",
}

func loadSpec(t *testing.T, dir string) *spec.Spec {
	t.Helper()
	s, err := spec.Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// staticAssets maps SHA-256 hashes of verbatim embedded asset files under
// modules/ (scripts, policies, certs — everything except .go, .cue, .tmpl,
// .md) to their module-relative path, so golden snapshots reference them
// instead of repeating static file bodies on every host.
var staticAssets = sync.OnceValue(func() map[[sha256.Size]byte]string {
	assets := map[[sha256.Size]byte]string{}
	root := filepath.Join("..", "..", "modules")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch filepath.Ext(p) {
		case ".go", ".cue", ".tmpl", ".md":
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) == 0 {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), p)
		assets[sha256.Sum256(data)] = filepath.ToSlash(rel)
		return nil
	})
	return assets
})

func formatParts(parts []bundle.Part) []byte {
	var buf bytes.Buffer
	for _, p := range parts {
		if p.Secret != nil {
			buf.WriteString("«")
			buf.WriteString(p.Secret.Provider)
			buf.WriteString(" ")
			buf.WriteString(p.Secret.Ref)
			if p.Secret.HMAC != "" {
				buf.WriteString(" hmac:")
				buf.WriteString(p.Secret.HMAC)
			}
			if p.Secret.Bcrypt {
				buf.WriteString(" bcrypt")
			}
			buf.WriteString("»")
			continue
		}
		buf.WriteString(p.Text)
		buf.Write(p.Data)
	}
	return buf.Bytes()
}

func formatManager(m bundle.Manager) string {
	if m.User == "" {
		return string(m.Init)
	}
	return fmt.Sprintf("%s(%s)", m.Init, m.User)
}

// snapshot renders a bundle as a single compact txtar-style text snapshot: a
// concise manifest header followed by one section per rendered file, with
// secrets shown as «PROVIDER REF ...» placeholders and verbatim embedded
// assets referenced by their source path in modules/ (edits to those static
// assets won't show up in golden diffs, since the asset file itself is the
// source of truth).
func snapshot(b *bundle.Bundle) []byte {
	var out bytes.Buffer

	// Manifest header: one concise line per resource instead of multi-line JSON.
	p := b.Platform
	var pfields []string
	pfields = append(pfields, "arch="+p.Arch, "stateDir="+p.StateDir, "init="+string(p.Init))
	if p.Sudo {
		pfields = append(pfields, "sudo=true")
	}
	if p.Packages != "" {
		pfields = append(pfields, "packages="+string(p.Packages))
	}
	pfields = append(pfields, "lsm="+string(p.LSM))
	if p.NetConfig != "" {
		pfields = append(pfields, "netconfig="+p.NetConfig)
	}
	fmt.Fprintf(&out, "host: %s  scope: %s\n", b.Host, b.Scope)
	fmt.Fprintf(&out, "platform: %s\n", strings.Join(pfields, " "))
	if len(b.Packages) > 0 {
		fmt.Fprintf(&out, "packages: %s\n", strings.Join(b.Packages, " "))
	}
	for _, r := range b.Requires {
		fmt.Fprintf(&out, "require: %s>=%s\n", r.Program, r.MinVersion)
	}
	for _, u := range b.Users {
		fmt.Fprintf(&out, "user: %s uid=%d gid=%d home=%s shell=%s", u.Name, u.UID, u.GID, u.Home, u.Shell)
		if u.Linger {
			out.WriteString(" linger=true")
		}
		out.WriteByte('\n')
	}
	for _, d := range b.Dirs {
		fmt.Fprintf(&out, "dir: %s %s %s\n", d.Mode, d.Owner, d.Path)
	}
	for _, s := range b.Secrets {
		fmt.Fprintf(&out, "secret: %s/%s", s.User, s.Name)
		if s.Unit != "" {
			fmt.Fprintf(&out, " unit=%s", s.Unit)
		}
		fmt.Fprintf(&out, " value=%s\n", string(formatParts(s.Parts)))
	}
	for _, u := range b.Units {
		fmt.Fprintf(&out, "unit: %s %s onChange=%s", formatManager(u.Manager), u.Name, u.OnChange)
		if u.Enable {
			out.WriteString(" enable=true")
		}
		if u.IgnoreFailure {
			out.WriteString(" ignoreFailure=true")
		}
		if u.Main {
			out.WriteString(" main=true")
		}
		if u.PartOf != "" {
			fmt.Fprintf(&out, " partOf=%s", u.PartOf)
		}
		out.WriteByte('\n')
	}
	for _, k := range b.PublicKeys {
		fmt.Fprintf(&out, "publicKey: %s kind=%s path=%s\n", k.Name, k.Kind, k.Path)
	}

	assets := staticAssets()
	for _, f := range b.Files {
		var meta []string
		meta = append(meta, f.Mode.String(), f.Owner)
		if f.Unit != "" {
			meta = append(meta, "unit="+f.Unit)
		}
		if f.Reloads != nil {
			meta = append(meta, "reloads="+formatManager(*f.Reloads))
		}
		if len(f.Trigger) > 0 {
			meta = append(meta, "trigger="+strings.Join(f.Trigger, " "))
		}
		if f.Artifact != nil {
			a := f.Artifact
			art := "artifact=" + a.URL + " sha256=" + a.SHA256
			if a.Extract != "" {
				art += " extract=" + a.Extract
			}
			meta = append(meta, art)
			fmt.Fprintf(&out, "\n-- %s (%s) --\n", f.Path, strings.Join(meta, " "))
			continue
		}
		content := formatParts(f.Parts)
		if src, ok := assets[sha256.Sum256(content)]; ok {
			meta = append(meta, "static="+src)
			fmt.Fprintf(&out, "\n-- %s (%s) --\n", f.Path, strings.Join(meta, " "))
			continue
		}
		if !utf8.Valid(content) {
			meta = append(meta, "encoding=base64")
			fmt.Fprintf(&out, "\n-- %s (%s) --\n%s\n", f.Path, strings.Join(meta, " "), base64.StdEncoding.EncodeToString(content))
			continue
		}
		fmt.Fprintf(&out, "\n-- %s (%s) --\n", f.Path, strings.Join(meta, " "))
		out.Write(content)
		if len(content) > 0 && content[len(content)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}

// TestGolden compiles every host and service of testdata/lab and compares each
// bundle with a single golden snapshot at testdata/lab/<name>.txtar.
func TestGolden(t *testing.T) {
	s := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
	root := filepath.Join("testdata", "lab")

	compilers := map[string]func(*spec.Spec, string) (*bundle.Bundle, error){}
	for _, name := range s.HostNames() {
		compilers[name] = Host
	}
	for name := range s.Services {
		compilers[name] = Service
	}
	if !*update {
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".txtar")
			if !ok || e.IsDir() {
				t.Errorf("%s/%s: unexpected entry in golden dir", root, e.Name())
				continue
			}
			if _, ok := compilers[name]; !ok {
				t.Errorf("%s/%s: no host or service of that name in the lab", root, e.Name())
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(compilers)) {
		compile := compilers[name]
		t.Run(name, func(t *testing.T) {
			b, err := compile(s, name)
			if err != nil {
				t.Fatal(err)
			}
			got := snapshot(b)
			file := filepath.Join(root, name+".txtar")

			if *update {
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}

			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/compile -update to create the golden files)", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from golden snapshot (-want +got):\n%s", file, unifiedDiff(want, got))
			}
		})
	}
}

// TestExamplesCompile loads and compiles every example lab (hosts, services,
// and warnings), ensuring all examples stay valid and free of warnings without
// duplicating golden snapshots for each one.
func TestExamplesCompile(t *testing.T) {
	for _, ex := range examples {
		t.Run(ex, func(t *testing.T) {
			s := loadSpec(t, filepath.Join("..", "..", "examples", ex))
			for _, h := range s.HostNames() {
				if _, err := Host(s, h); err != nil {
					t.Errorf("host %s: %v", h, err)
				}
			}
			services := slices.Sorted(maps.Keys(s.Services))
			for _, svc := range services {
				if _, err := Service(s, svc); err != nil {
					t.Errorf("service %s: %v", svc, err)
				}
			}
			if ws, err := Warnings(s, services); err != nil || len(ws) != 0 {
				t.Errorf("warnings = %q, %v; want none", ws, err)
			}
		})
	}
}

func TestHostErrors(t *testing.T) {
	jetkvm := bundle.Platform{Arch: "arm", StateDir: "/userdata/hl", Init: bundle.InitD}
	host := func(p bundle.Platform, mods map[string]string) spec.Host {
		h := spec.Host{Platform: p, Modules: map[string]json.RawMessage{}}
		for name, raw := range mods {
			h.Modules[name] = json.RawMessage(raw)
		}
		return h
	}
	s := &spec.Spec{Hosts: map[string]spec.Host{
		"unknown-module": host(jetkvm, map[string]string{"a": `{"module": "nope"}`}),
		"unknown-option": host(jetkvm, map[string]string{"a": `{"module": "devices.jetkvm.blockHTTP", "initScript": "S15x", "port": 80}`}),
		"conflict": host(jetkvm, map[string]string{
			"a": `{"module": "devices.jetkvm.blockHTTP", "initScript": "S15x"}`,
			"b": `{"module": "devices.jetkvm.blockHTTP", "initScript": "S15x"}`,
		}),
	}}
	for name, want := range map[string]string{
		"nope":           `no host "nope"`,
		"unknown-module": `unknown module "nope"`,
		"unknown-option": `unknown field "port"`,
		"conflict":       "/etc/init.d/S15x is added by both a and b",
	} {
		if _, err := Host(s, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Host(%s) = %v, want an error containing %q", name, err, want)
		}
	}
}

func TestPackagesNeedPackageManager(t *testing.T) {
	b := &bundle.Bundle{Host: "kvm", Platform: bundle.Platform{Init: bundle.InitD}, Packages: []string{"restic"}}
	if err := checkPackages(b); err == nil || !strings.Contains(err.Error(), "need a package manager") {
		t.Errorf("checkPackages without a package manager = %v, want an error", err)
	}
	for _, pm := range []bundle.PackageManager{bundle.Apt, bundle.Transactional} {
		b.Platform.Packages = pm
		if err := checkPackages(b); err != nil {
			t.Errorf("checkPackages with %s = %v", pm, err)
		}
	}
}

// unifiedDiff returns a line diff (-want/+got) with up to 3 lines of context
// around each changed region.
func unifiedDiff(want, got []byte) string {
	a := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
	b := strings.Split(strings.TrimSuffix(string(got), "\n"), "\n")

	// Trim matching prefix and suffix so small edits in large snapshots stay fast.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]

	// LCS table over the differing middle slice.
	dp := make([][]int, len(am)+1)
	for i := range dp {
		dp[i] = make([]int, len(bm)+1)
	}
	for i := range slices.Backward(am) {
		for j := range slices.Backward(bm) {
			if am[i] == bm[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}

	type op struct {
		kind byte // ' ', '-', '+'
		line string
	}
	var ops []op
	for _, l := range a[:pre] {
		ops = append(ops, op{' ', l})
	}
	for i, j := 0, 0; i < len(am) || j < len(bm); {
		switch {
		case i < len(am) && j < len(bm) && am[i] == bm[j]:
			ops = append(ops, op{' ', am[i]})
			i++
			j++
		case i < len(am) && (j == len(bm) || dp[i+1][j] >= dp[i][j+1]):
			ops = append(ops, op{'-', am[i]})
			i++
		default:
			ops = append(ops, op{'+', bm[j]})
			j++
		}
	}
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, op{' ', l})
	}

	const ctx = 3
	var out strings.Builder
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		start := max(0, i-ctx)
		end := i
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			// Include matching lines between nearby changes.
			next := end
			for next < len(ops) && ops[next].kind == ' ' {
				next++
			}
			if next < len(ops) && next-end <= 2*ctx {
				end = next
				continue
			}
			end = min(len(ops), end+ctx)
			break
		}
		if out.Len() > 0 {
			out.WriteString("...\n")
		}
		for _, o := range ops[start:end] {
			out.WriteByte(o.kind)
			out.WriteString(o.line)
			out.WriteByte('\n')
		}
		i = end
	}
	return out.String()
}

func TestUnifiedDiff(t *testing.T) {
	want := "a\nb\nc\nd\ne\nf\ng\n"
	got := "a\nb\nc\nD\ne\nf\ng\n"
	diff := unifiedDiff([]byte(want), []byte(got))
	if !strings.Contains(diff, "-d\n+D\n") || !strings.Contains(diff, " c\n") || !strings.Contains(diff, " e\n") {
		t.Errorf("unexpected diff:\n%s", diff)
	}
}
