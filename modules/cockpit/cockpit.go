// Package cockpit holds modules for Cockpit, the Pis' web console. Their
// options are in cockpit.cue.
package cockpit

import (
	"embed"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// TLS mirrors #TLS.
type TLS struct {
	Hook   string `json:"hook"`
	Domain string `json:"domain"`
}

// Render adds the deploy hook. lego reads it on each run, so changing it
// restarts nothing.
func (t *TLS) Render(_ modules.Host, b *modules.Builder) error {
	return b.Template(bundle.File{Path: t.Hook, Owner: modules.RootOwner, Mode: 0o755}, tmpl, "install-cert.tmpl", map[string]string{
		"Dir":    "/etc/cockpit/ws-certs.d",
		"Domain": t.Domain,
	})
}
