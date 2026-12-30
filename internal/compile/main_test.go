package compile

import (
	"os"
	"testing"
	"testing/fstest"

	"github.com/pdeslaur/hl"
	_ "github.com/pdeslaur/hl/modules/standard"
)

// TestMain registers stand-ins for the hlet builds hosts install, so the
// goldens don't change with each build of hlet, or need one.
func TestMain(m *testing.M) {
	hl.RegisterAgentBins(fstest.MapFS{
		"hlet-linux-arm64": {Data: []byte("hlet for linux/arm64\n")},
		"hlet-linux-amd64": {Data: []byte("hlet for linux/amd64\n")},
	})
	os.Exit(m.Run())
}
