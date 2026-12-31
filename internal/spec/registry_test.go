package spec

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"cuelang.org/go/cue"

	"github.com/pdeslaur/hl"
)

func TestLoadOwnModule(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("testdata", "own-module"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkChrony(t, s)
}

// TestLoadWithoutModule checks that a spec with no module file, in its
// directory or above it, still imports hl's packages.
func TestLoadWithoutModule(t *testing.T) {
	dir := t.TempDir()
	lab, err := os.ReadFile(filepath.Join("testdata", "own-module", "lab.cue"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lab.cue"), lab, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkChrony(t, s)
	if _, err := os.Stat(filepath.Join(dir, "cue.mod")); !os.IsNotExist(err) {
		t.Errorf("Load wrote a module file into the spec: %v", err)
	}
}

// checkChrony checks pi's time module in testdata/own-module's spec.
func checkChrony(t *testing.T, s *Spec) {
	t.Helper()
	var chrony struct {
		Module  string   `json:"module"`
		Servers []string `json:"servers"`
	}
	if err := json.Unmarshal(s.Hosts["pi"].Modules["time"], &chrony); err != nil {
		t.Fatal(err)
	}
	if chrony.Module != "time.chrony" || strings.Join(chrony.Servers, ",") != "time.example.com" {
		t.Errorf("chrony = %+v", chrony)
	}
}

// extraModule returns a third-party CUE module, such as a custom hl binary
// passes to hl.RegisterCUE.
func extraModule() fs.FS {
	return fstest.MapFS{
		"cue.mod/module.cue": {Data: []byte(`module: "example.com/extra@v0"
language: version: "v0.9.0"
`)},
		"greet/greet.cue": {Data: []byte(`package greet

Server: "hello.example.com"
`)},
	}
}

// TestBuildThirdPartyModule checks that a spec with no module file imports the
// packages of a third-party module served next to hl's. It gives the modules to
// newRegistry, because hl.RegisterCUE would leak its module into other tests.
func TestBuildThirdPartyModule(t *testing.T) {
	// Fail, rather than reach for the network, if hl doesn't serve the module.
	t.Setenv("CUE_REGISTRY", "none")
	dir := t.TempDir()
	lab := `package lab

import "example.com/extra/greet"

server: greet.Server
`
	if err := os.WriteFile(filepath.Join(dir, "lab.cue"), []byte(lab), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := newRegistry([]fs.FS{hl.CUE, extraModule()}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v, err := build(dir, reg, defaultDevIDDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.LookupPath(cue.ParsePath("server")).String()
	if err != nil {
		t.Fatal(err)
	}
	if want := "hello.example.com"; got != want {
		t.Errorf("server = %q, want %q", got, want)
	}
}

// TestDuplicateModule checks that a CUE module can't be registered twice.
func TestDuplicateModule(t *testing.T) {
	extra := extraModule()
	_, err := newRegistry([]fs.FS{hl.CUE, extra, extra}, t.TempDir())
	if want := "example.com/extra@v0 registered twice"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("newRegistry = %v, want an error containing %q", err, want)
	}
}

// TestEmbeddedCUE checks that hl embeds every CUE file of its packages, so a
// spec in another module sees what a spec in this one does.
func TestEmbeddedCUE(t *testing.T) {
	root := filepath.Join("..", "..")
	var want []string
	for _, dir := range []string{"schema", "modules", "bastions"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(p, ".cue") {
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return err
				}
				want = append(want, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	roots, err := filepath.Glob(filepath.Join(root, "*.cue"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range roots {
		want = append(want, filepath.Base(p))
	}
	want = append(want, "cue.mod/module.cue")

	var got []string
	err = fs.WalkDir(hl.CUE, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			got = append(got, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("embedded CUE files = %v, want %v", got, want)
	}

	// The embedded module file is the one on disk.
	disk, err := os.ReadFile(filepath.Join(root, "cue.mod", "module.cue"))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := fs.ReadFile(hl.CUE, "cue.mod/module.cue")
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != string(embedded) {
		t.Error("embedded cue.mod/module.cue differs from the file on disk")
	}
}

// TestExtractOnce checks that loads share one extraction of hl's CUE module.
func TestExtractOnce(t *testing.T) {
	cache := t.TempDir()
	for range 2 {
		if _, err := Load(context.Background(), filepath.Join("testdata", "own-module"), cache); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(cache, "cue", "github.com", "pdeslaur", "hl@v0"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].IsDir() || strings.HasPrefix(entries[0].Name(), ".tmp-") {
		t.Errorf("extracted = %v, want one directory", entries)
	}
}
