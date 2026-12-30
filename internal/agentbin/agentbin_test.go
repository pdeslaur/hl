package agentbin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pdeslaur/hl"
)

// register registers files until the test ends. The registration is shared by
// the whole test run, so tests that use it can't run in parallel.
func register(t *testing.T, files fs.FS) {
	t.Helper()
	prev := hl.AgentBins()
	if prev == nil {
		// RegisterAgentBins refuses nil; with no files, lookups find hl's own.
		prev = fstest.MapFS{}
	}
	hl.RegisterAgentBins(files)
	t.Cleanup(func() { hl.RegisterAgentBins(prev) })
}

func TestRegisterAgentBins(t *testing.T) {
	want := []byte("fake-agent-binary")
	wantSum := sha256.Sum256(want)
	register(t, fstest.MapFS{
		"bin/hl-agent-linux-arm64": {Data: want},
		"hl-agent-linux-amd64":     {Data: want},
	})
	for _, arch := range []string{"arm64", "amd64"} {
		got, err := For(arch)
		if err != nil {
			t.Fatalf("For(%s): %v", arch, err)
		}
		if string(got.Data) != string(want) || got.SHA256 != hex.EncodeToString(wantSum[:]) {
			t.Errorf("For(%s) = %+v", arch, got)
		}
	}
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A gzipped build is decompressed, and named by the decompressed build's
// sha256: what hosts install doesn't change.
func TestRegisterAgentBinsGzipped(t *testing.T) {
	want := []byte("fake-agent-binary")
	wantSum := sha256.Sum256(want)
	register(t, fstest.MapFS{
		"bin/hl-agent-linux-arm64.gz": {Data: gzipped(t, want)},
		"hl-agent-linux-amd64.gz":     {Data: gzipped(t, want)},
	})
	for _, arch := range []string{"arm64", "amd64"} {
		got, err := For(arch)
		if err != nil {
			t.Fatalf("For(%s): %v", arch, err)
		}
		if string(got.Data) != string(want) || got.SHA256 != hex.EncodeToString(wantSum[:]) {
			t.Errorf("For(%s) = %+v", arch, got)
		}
	}
}

func TestCorruptAgentBin(t *testing.T) {
	register(t, fstest.MapFS{"bin/hl-agent-linux-arm64.gz": {Data: []byte("not gzip")}})
	if _, err := For("arm64"); err == nil || !strings.Contains(err.Error(), "hl-agent-linux-arm64.gz") {
		t.Errorf("For(arm64) error = %v, want one naming the archive", err)
	}
}

func TestHlet(t *testing.T) {
	want := []byte("fake-hlet-binary")
	register(t, fstest.MapFS{
		"bin/hlet-linux-arm64":    {Data: want},
		"bin/hlet-linux-amd64.gz": {Data: gzipped(t, want)},
	})
	for _, arch := range []string{"arm64", "amd64"} {
		got, err := Hlet(arch)
		if err != nil {
			t.Fatalf("Hlet(%s): %v", arch, err)
		}
		if string(got) != string(want) {
			t.Errorf("Hlet(%s) = %q, want %q", arch, got, want)
		}
	}
}

// The arch is made up, so hl's own builds never have it.
func TestHletMissing(t *testing.T) {
	register(t, fstest.MapFS{})
	want := "no hlet for linux/fake in this hl build: run `go generate ./internal/agentbin` and reinstall hl"
	if _, err := Hlet("fake"); err == nil || err.Error() != want {
		t.Errorf("Hlet(fake) error = %v, want %q", err, want)
	}
}

// useBins makes lookups find only custom, as if registered, and own, as if
// built into hl, until the test ends. A nil custom is a standard hl's.
func useBins(t *testing.T, custom, own fs.FS) {
	t.Helper()
	prevRegistered, prevEmbedded := registered, embedded
	t.Cleanup(func() { registered, embedded = prevRegistered, prevEmbedded })
	registered = func() fs.FS { return custom }
	embedded = own
}

// lookups are the exported lookups, by the name of the binary they return.
var lookups = map[string]func(arch string) ([]byte, error){
	"hl-agent": func(arch string) ([]byte, error) {
		b, err := For(arch)
		return b.Data, err
	},
	"hlet": Hlet,
}

// The README is always there, so this needs no generated builds.
func TestEmbedded(t *testing.T) {
	if _, err := fs.Stat(embedded, "bin/README.md"); err != nil {
		t.Errorf("hl doesn't embed the bin directory: %v", err)
	}
}

func TestFallbackToEmbedded(t *testing.T) {
	for bin, lookup := range lookups {
		name := "bin/" + bin + "-linux-arm64"
		for desc, custom := range map[string]fs.FS{
			"nothing registered": nil,
			"no files":           fstest.MapFS{},
			"another arch":       fstest.MapFS{"bin/" + bin + "-linux-amd64": {Data: []byte("custom")}},
			"empty file":         fstest.MapFS{name: {}},
		} {
			t.Run(bin+"/"+desc, func(t *testing.T) {
				useBins(t, custom, fstest.MapFS{name + ".gz": {Data: gzipped(t, []byte("embedded"))}})
				got, err := lookup("arm64")
				if err != nil || string(got) != "embedded" {
					t.Errorf("got %q, %v, want the embedded build", got, err)
				}
			})
		}
	}
}

// Of several copies, the first in this order wins. If it's damaged, the lookup
// fails instead of using the next one.
func TestLookupOrder(t *testing.T) {
	for bin, lookup := range lookups {
		name := bin + "-linux-arm64"
		copies := []struct {
			source, path string
		}{
			{"custom", "bin/" + name + ".gz"},
			{"custom", "bin/" + name},
			{"custom", name + ".gz"},
			{"custom", name},
			{"embedded", "bin/" + name + ".gz"},
			{"embedded", "bin/" + name},
		}
		for i, first := range copies {
			// Only the first copy and those after it are there.
			files := map[string]fstest.MapFS{"custom": {}, "embedded": {}}
			for _, c := range copies[i:] {
				data := []byte(c.source + " " + c.path)
				if strings.HasSuffix(c.path, ".gz") {
					data = gzipped(t, data)
				}
				files[c.source][c.path] = &fstest.MapFile{Data: data}
			}
			want := first.source + " " + first.path
			t.Run(want, func(t *testing.T) {
				useBins(t, files["custom"], files["embedded"])
				got, err := lookup("arm64")
				if err != nil || string(got) != want {
					t.Errorf("got %q, %v, want %q", got, err, want)
				}
			})
			if !strings.HasSuffix(first.path, ".gz") {
				continue
			}
			archive := files[first.source][first.path].Data
			for desc, data := range map[string][]byte{
				"not gzip":  []byte("not gzip"),
				"cut short": archive[:len(archive)-4],
			} {
				t.Run(want+"/"+desc, func(t *testing.T) {
					damaged := maps.Clone(files)
					damaged[first.source] = maps.Clone(files[first.source])
					damaged[first.source][first.path] = &fstest.MapFile{Data: data}
					useBins(t, damaged["custom"], damaged["embedded"])
					got, err := lookup("arm64")
					if prefix := bin + " for linux/arm64: " + first.path + ": "; err == nil || !strings.HasPrefix(err.Error(), prefix) {
						t.Errorf("got %q, %v, want an error starting with %q", got, err, prefix)
					}
				})
			}
		}
	}
}

func TestForMissing(t *testing.T) {
	useBins(t, nil, fstest.MapFS{})
	want := "no hl-agent for linux/arm64 in this hl build: run `go generate ./internal/agentbin` and reinstall hl"
	if _, err := For("arm64"); err == nil || err.Error() != want {
		t.Errorf("For(arm64) error = %v, want %q", err, want)
	}
}
