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
