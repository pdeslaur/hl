// Package cockpit holds modules for Cockpit, the Pis' web console. Their
// options are in cockpit.cue.
package cockpit

import (
	"embed"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

// TLS mirrors #TLS.
type TLS struct {
	Hook   string `json:"hook"`
	Domain string `json:"domain"`
}

// Render adds the deploy hook. lego reads it on each run, so changing it
// restarts nothing.
func (t *TLS) Render(_ modules.Host, b *modules.Builder) error {
	text, err := modules.Render(tmpl, "install-cert.tmpl", map[string]string{
		"Dir":    "/etc/cockpit/ws-certs.d",
		"Domain": t.Domain,
	})
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: t.Hook, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(text)}})
	return nil
}
