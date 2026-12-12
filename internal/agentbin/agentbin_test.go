package agentbin

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"testing/fstest"

	"github.com/pdeslaur/hl"
)

func TestRegisterAgentBins(t *testing.T) {
	want := []byte("fake-agent-binary")
	wantSum := sha256.Sum256(want)
	hl.RegisterAgentBins(fstest.MapFS{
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
