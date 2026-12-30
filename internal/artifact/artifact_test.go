package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

// entry is one member of a test archive.
type entry struct {
	name     string
	typeflag byte
	data     string
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var entries []entry
	for name, data := range files {
		entries = append(entries, entry{name, tar.TypeReg, data})
	}
	return tarEntries(t, entries)
}

// tarEntries packs the entries into a .tar.gz, in order.
func tarEntries(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.data)), Typeflag: e.typeflag}
		if e.typeflag == tar.TypeSymlink {
			hdr.Linkname = "other"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func server(t *testing.T, body []byte) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestFetchExtractsAndCaches(t *testing.T) {
	archive := tarball(t, map[string]string{"LICENSE": "MIT", "lego": "binary"})
	srv, hits := server(t, archive)
	cache := t.TempDir()
	a := bundle.Artifact{URL: srv.URL + "/lego.tar.gz", SHA256: sum(archive), Extract: "lego"}

	for range 2 {
		p, err := Fetch(context.Background(), srv.Client(), cache, a)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "binary" {
			t.Errorf("contents = %q, want %q", got, "binary")
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("downloaded %d times, want 1", n)
	}
}

func TestFetchPlainFile(t *testing.T) {
	body := []byte("plain")
	srv, _ := server(t, body)
	p, err := Fetch(context.Background(), srv.Client(), t.TempDir(), bundle.Artifact{URL: srv.URL + "/x.pem", SHA256: sum(body)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(p, "x.pem") {
		t.Errorf("path = %s, want it to end in x.pem", p)
	}
}

func TestFetchChecksumMismatch(t *testing.T) {
	srv, _ := server(t, []byte("tampered"))
	cache := t.TempDir()
	_, err := Fetch(context.Background(), srv.Client(), cache, bundle.Artifact{URL: srv.URL + "/x", SHA256: sum([]byte("original"))})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want a checksum error", err)
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 0 {
		t.Errorf("cache has %d entries after a failed download, want none", len(entries))
	}
}

func TestFetchMissingMember(t *testing.T) {
	archive := tarball(t, map[string]string{"README": "x"})
	srv, _ := server(t, archive)
	_, err := Fetch(context.Background(), srv.Client(), t.TempDir(), bundle.Artifact{URL: srv.URL + "/x", SHA256: sum(archive), Extract: "lego"})
	if err == nil || !strings.Contains(err.Error(), "no lego") {
		t.Fatalf("err = %v, want a missing-member error", err)
	}
}

func TestFetchArchiveEntries(t *testing.T) {
	const name = "spire-1.16.0/bin/spire-agent"
	file := entry{name, tar.TypeReg, "binary"}
	dotFile := entry{"./" + name, tar.TypeReg, "binary"}
	dir := entry{name + "/", tar.TypeDir, ""}
	link := entry{name, tar.TypeSymlink, ""}

	tests := []struct {
		name    string
		entries []entry
		missing bool
	}{
		{name: "nested", entries: []entry{file}},
		{name: "leading dot", entries: []entry{dotFile}},
		{name: "directory only", entries: []entry{dir}, missing: true},
		{name: "symlink only", entries: []entry{link}, missing: true},
		{name: "directory first", entries: []entry{dir, file}},
		{name: "symlink first", entries: []entry{link, file}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := tarEntries(t, tt.entries)
			srv, _ := server(t, archive)
			cache := t.TempDir()
			a := bundle.Artifact{URL: srv.URL + "/x.tar.gz", SHA256: sum(archive), Extract: name}
			dest := filepath.Join(cache, "artifacts", a.SHA256, "spire-agent")

			p, err := Fetch(context.Background(), srv.Client(), cache, a)
			if tt.missing {
				if err == nil || !strings.Contains(err.Error(), "no "+name) {
					t.Errorf("err = %v, want a missing-member error", err)
				}
				if _, err := os.Lstat(dest); !os.IsNotExist(err) {
					t.Errorf("lstat %s: %v, want no cached file", dest, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p != dest {
				t.Errorf("path = %s, want %s", p, dest)
			}
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "binary" {
				t.Errorf("contents = %q, want %q", got, "binary")
			}
		})
	}
}
