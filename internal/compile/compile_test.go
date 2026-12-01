package compile

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// labs are the specs the golden test compiles, by their golden files'
// directory under testdata: the test lab, and the examples as each compiles.
var labs = map[string]string{
	"lab":                  filepath.Join("..", "..", "testdata", "lab"),
	"01-one-service":       filepath.Join("..", "..", "examples", "01-one-service"),
	"02-https-and-backups": filepath.Join("..", "..", "examples", "02-https-and-backups"),
	"03-two-hosts-vlans":   filepath.Join("..", "..", "examples", "03-two-hosts-vlans"),
	"04-identity":          filepath.Join("..", "..", "examples", "04-identity"),
	"05-edge":              filepath.Join("..", "..", "examples", "05-edge"),
}

func loadSpec(t *testing.T, dir string) *spec.Spec {
	t.Helper()
	s, err := spec.Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// snapshot renders a bundle as a tree: bundle.json lists dirs, files and
// units, and files/<path> holds each file's contents with secrets shown as
// «PROVIDER REF hmac:NAME» placeholders.
func snapshot(t *testing.T, b *bundle.Bundle) map[string][]byte {
	t.Helper()
	type file struct {
		Path     string           `json:"path"`
		Owner    string           `json:"owner"`
		Mode     bundle.Mode      `json:"mode"`
		Unit     string           `json:"unit,omitempty"`
		Reloads  *bundle.Manager  `json:"reloads,omitempty"`
		Trigger  []string         `json:"trigger,omitempty"`
		Contents string           `json:"contents,omitempty"`
		Artifact *bundle.Artifact `json:"artifact,omitempty"`
	}
	summary := struct {
		Host       string                `json:"host"`
		Scope      string                `json:"scope"`
		Platform   bundle.Platform       `json:"platform"`
		Packages   []string              `json:"packages,omitempty"`
		Users      []bundle.User         `json:"users,omitempty"`
		Dirs       []bundle.Dir          `json:"dirs"`
		Files      []file                `json:"files"`
		Secrets    []bundle.PodmanSecret `json:"secrets,omitempty"`
		Units      []bundle.Unit         `json:"units"`
		Requires   []bundle.Requirement  `json:"requires,omitempty"`
		PublicKeys []bundle.PublicKey    `json:"publicKeys,omitempty"`
	}{Host: b.Host, Scope: b.Scope, Platform: b.Platform, Packages: b.Packages, Users: b.Users, Dirs: b.Dirs, Secrets: b.Secrets, Units: b.Units, Requires: b.Requires, PublicKeys: b.PublicKeys}

	out := map[string][]byte{}
	for _, f := range b.Files {
		sf := file{Path: f.Path, Owner: f.Owner, Mode: f.Mode, Unit: f.Unit, Reloads: f.Reloads, Trigger: f.Trigger, Artifact: f.Artifact}
		if f.Artifact == nil {
			var buf bytes.Buffer
			for _, p := range f.Parts {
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
			sf.Contents = "files" + f.Path
			out[sf.Contents] = buf.Bytes()
		}
		summary.Files = append(summary.Files, sf)
	}
	j, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	out["bundle.json"] = append(j, '\n')
	return out
}

// TestGolden compiles every host and service of each lab and compares the
// bundles with testdata/<lab>/<name>.
func TestGolden(t *testing.T) {
	for lab, dir := range labs {
		t.Run(lab, func(t *testing.T) { golden(t, loadSpec(t, dir), filepath.Join("testdata", lab)) })
	}
}

func golden(t *testing.T, s *spec.Spec, root string) {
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
			if _, ok := compilers[e.Name()]; !ok {
				t.Errorf("%s/%s: no host or service of that name in the lab", root, e.Name())
			}
		}
	}
	for name, compile := range compilers {
		t.Run(name, func(t *testing.T) {
			b, err := compile(s, name)
			if err != nil {
				t.Fatal(err)
			}
			got := snapshot(t, b)
			dir := filepath.Join(root, name)

			if *update {
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				for rel, data := range got {
					p := filepath.Join(dir, rel)
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return
			}

			want := map[string][]byte{}
			err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(dir, p)
				want[filepath.ToSlash(rel)] = data
				return nil
			})
			if err != nil {
				t.Fatalf("%v (run go test -update to create the golden files)", err)
			}
			for rel, data := range got {
				if w, ok := want[rel]; !ok {
					t.Errorf("%s: not in the golden files", rel)
				} else if !bytes.Equal(data, w) {
					t.Errorf("%s differs from the golden file:\ngot:\n%s\nwant:\n%s", rel, data, w)
				}
			}
			for rel := range want {
				if _, ok := got[rel]; !ok {
					t.Errorf("%s: golden file not produced by the compiler", rel)
				}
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
