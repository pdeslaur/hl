package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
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

// truncatedTarball returns a valid gzip stream whose tar ends partway through
// the named file.
func truncatedTarball(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: 100, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	// Closing tw would report the missing bytes, so close only gz.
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
	cache := t.TempDir()
	p, err := Fetch(context.Background(), srv.Client(), cache, bundle.Artifact{URL: srv.URL + "/x.pem", SHA256: sum(body)})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cache, "artifacts", sum(body), "x.pem"); p != want {
		t.Errorf("path = %s, want %s", p, want)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "plain" {
		t.Errorf("contents = %q, want %q", got, "plain")
	}
}

func TestFetchChecksumMismatch(t *testing.T) {
	srv, _ := server(t, []byte("tampered"))
	cache := t.TempDir()
	_, err := Fetch(context.Background(), srv.Client(), cache, bundle.Artifact{URL: srv.URL + "/x", SHA256: sum([]byte("original"))})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want a checksum error", err)
	}
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("cache has %d entries after a failed download, want none", len(entries))
	}
}

func TestFetchFailureLeavesNoFiles(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   []byte
		want   string
	}{
		{name: "not found", status: http.StatusNotFound, body: []byte("not found"), want: "404 Not Found"},
		{name: "not gzip", status: http.StatusOK, body: []byte("not a gzip archive"), want: "gzip: invalid header"},
		{name: "truncated member", status: http.StatusOK, body: truncatedTarball(t, "lego"), want: "unexpected EOF"},
		{name: "missing member", status: http.StatusOK, body: tarball(t, map[string]string{"README": "x"}), want: "no lego"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write(tt.body)
			}))
			t.Cleanup(srv.Close)
			cache := t.TempDir()
			// The checksum matches, so only the check under test can fail.
			a := bundle.Artifact{URL: srv.URL + "/x.tar.gz", SHA256: sum(tt.body), Extract: "lego"}

			_, err := Fetch(context.Background(), srv.Client(), cache, a)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
			err = filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
				// A failed extraction may leave its empty folder, an HTTP error nothing.
				if err == nil && p != cache && (!d.IsDir() || tt.status != http.StatusOK) {
					t.Errorf("%s is left in the cache", p)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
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
