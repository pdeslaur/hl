package agentbin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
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
