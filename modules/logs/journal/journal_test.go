package journal

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/moduletest"
	_ "github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// With SELinux, the server's port is relabeled, so it must be named and
// unprivileged: a well-known port, or the default 443, would change what
// other domains may reach.
func TestSELinuxPort(t *testing.T) {
	host := modules.Host{Name: "test", Platform: bundle.Platform{Init: bundle.Systemd, LSM: bundle.SELinux}}
	for _, url := range []string{
		"https://logs.example.com/insert/journald",
		"https://logs.example.com:443/insert/journald",
		"https://logs.example.com:514",
	} {
		u := &Upload{URL: url, Name: "journal-upload", Unit: "systemd-journal-upload.service"}
		b := modules.NewBuilder(&bundle.Bundle{}, "journal", map[string]string{})
		err := u.Render(host, b)
		if err == nil || !strings.Contains(err.Error(), "must name a port of 1024 or above") {
			t.Errorf("%s: err = %v, want the port refused", url, err)
		}
	}

	u := &Upload{URL: "https://logs.example.com:9504/insert/journald", Name: "journal-upload", Unit: "systemd-journal-upload.service"}
	b := modules.NewBuilder(&bundle.Bundle{}, "journal", map[string]string{})
	if err := u.Render(host, b); err != nil {
		t.Fatalf("port 9504: %v", err)
	}
}

// TestNeedsWhatItExports checks that the uploader asks for the SPIRE agent,
// and exports the workload it gets an SVID for.
func TestNeedsWhatItExports(t *testing.T) {
	def := moduletest.Definition(t, ".", "#Upload")
	moduletest.CheckSPIFFE(t, def, `{"url": "https://logs.example.com:9504/insert/journald"}`, new(Upload))
}
