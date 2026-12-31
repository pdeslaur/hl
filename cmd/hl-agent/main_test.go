package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/wire"
)

// An apply that fails before it needs any blob still reads them all, or hl
// would stay blocked sending them.
func TestFailedApplyReadsEveryBlob(t *testing.T) {
	data := strings.Repeat("x", 2000)
	var in bytes.Buffer
	// Two bundles of one scope are refused before anything is read or applied.
	bundles := []*wire.Resolved{{Scope: "svc"}, {Scope: "svc"}}
	if err := wire.WriteApply(&in, bundles, []wire.Blob{{
		SHA256: "abc",
		Size:   int64(len(data)),
		Open:   func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(data)), nil },
	}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err := run(t.Context(), []string{"apply", "--state", dir, "--root", dir}, &in, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "svc") {
		t.Errorf("run: %v, want it to refuse the second svc", err)
	}
	if in.Len() != 0 {
		t.Errorf("%d bytes left unread", in.Len())
	}
}
