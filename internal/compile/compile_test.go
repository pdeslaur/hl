package compile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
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
				t.Errorf("%s differs from golden snapshot (-want +got):\n%s", file, deploy.Diff(string(want), string(got)))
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
		"unknown-nas-option": {Platform: jetkvm, NAS: json.RawMessage(`{"server": "nas"}`)},
	}}
	for name, want := range map[string]string{
		"nope":               `no host "nope"`,
		"unknown-module":     `unknown module "nope"`,
		"unknown-option":     `unknown field "port"`,
		"unknown-nas-option": `host nas: json: unknown field "server"`,
		"conflict":           "/etc/init.d/S15x is added by both a and b",
	} {
		if _, err := Host(s, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Host(%s) = %v, want an error containing %q", name, err, want)
		}
	}
}

// testRender is a module that renders what its options say, or fails.
type testRender struct {
	Packages []string `json:"packages,omitempty"`
	Files    []string `json:"files,omitempty"`
	Fail     string   `json:"fail,omitempty"`
}

func (m *testRender) Render(_ modules.Host, b *modules.Builder) error {
	b.Package(m.Packages...)
	for _, path := range m.Files {
		b.File(bundle.File{Path: path, Owner: modules.RootOwner, Mode: 0o644})
	}
	if m.Fail != "" {
		return errors.New(m.Fail)
	}
	return nil
}

func init() {
	modules.Register("compiletest.render", func() any { return new(testRender) })
}

// TestRender compiles one module as a host's, a service's and a workload's,
// which must accept and refuse the same things.
func TestRender(t *testing.T) {
	const (
		restic   = `{"module": "compiletest.render", "packages": ["restic"]}`
		fails    = `{"module": "compiletest.render", "fail": "render failed"}`
		conflict = `{"module": "compiletest.render", "files": ["/etc/render", "/etc/render"]}`
	)
	for _, kind := range []struct {
		name string
		// compile compiles the module x, on the host h.
		compile func(h spec.Host, x map[string]json.RawMessage) (*bundle.Bundle, error)
		// renderErr prefixes the errors Render returns, and bundleErr those
		// about what it added.
		renderErr, bundleErr string
	}{
		{"host", func(h spec.Host, x map[string]json.RawMessage) (*bundle.Bundle, error) {
			h.Modules = x
			return Host(&spec.Spec{Hosts: map[string]spec.Host{"h": h}}, "h")
		}, "host h, module x: ", "host h: "},
		{"service", func(h spec.Host, x map[string]json.RawMessage) (*bundle.Bundle, error) {
			h.Services = []string{"x"}
			return Service(&spec.Spec{Hosts: map[string]spec.Host{"h": h}, Services: x}, "x")
		}, "service x: ", "service x: "},
		{"workload", func(h spec.Host, x map[string]json.RawMessage) (*bundle.Bundle, error) {
			h.Workloads = []string{"x"}
			return Workload(&spec.Spec{Hosts: map[string]spec.Host{"h": h}, Workloads: x}, "x")
		}, "workload x: ", "workload x: "},
	} {
		for _, tt := range []struct {
			name, module string
			packages     bundle.PackageManager
			wantPackages []string
			wantErr      string
		}{
			{name: "packages with apt", module: restic, packages: bundle.Apt, wantPackages: []string{"restic"}},
			{name: "packages with transactional-update", module: restic, packages: bundle.Transactional, wantPackages: []string{"restic"}},
			{name: "packages without a package manager", module: restic,
				wantErr: kind.bundleErr + "packages [restic] need a package manager, which h's platform doesn't have"},
			{name: "render error", module: fails, wantErr: kind.renderErr + "render failed"},
			{name: "file conflict", module: conflict, wantErr: kind.bundleErr + "/etc/render is added by both x and x"},
		} {
			t.Run(kind.name+"/"+tt.name, func(t *testing.T) {
				h := spec.Host{Platform: bundle.Platform{Packages: tt.packages}}
				b, err := kind.compile(h, map[string]json.RawMessage{"x": json.RawMessage(tt.module)})
				if tt.wantErr != "" {
					if err == nil || err.Error() != tt.wantErr {
						t.Errorf("error = %v, want %s", err, tt.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(b.Packages, tt.wantPackages) {
					t.Errorf("packages = %v, want %v", b.Packages, tt.wantPackages)
				}
			})
		}
	}
}
