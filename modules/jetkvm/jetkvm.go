// Package jetkvm holds modules specific to JetKVM devices. Their options are
// in jetkvm.cue.
package jetkvm

import (
	"embed"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

const owner = "root:root"

// TLS mirrors #TLS.
type TLS struct {
	Hook string `json:"hook"`
}

// Render adds the deploy hook. lego reads it on each run, so changing it
// restarts nothing.
func (t *TLS) Render(_ modules.Host, b *modules.Builder) error {
	text, err := modules.Render(tmpl, "install-cert.tmpl", map[string]string{
		"TLSDir":    "/userdata/jetkvm/tls",
		"KVMConfig": "/userdata/kvm_config.json",
	})
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: t.Hook, Owner: owner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(text)}})
	return nil
}

// BlockHTTP mirrors #BlockHTTP.
type BlockHTTP struct {
	InitScript string `json:"initScript"`
}

// Render adds the init script. It only knows start, which replaces the rules,
// so a change starts it again rather than restarting it.
func (h *BlockHTTP) Render(_ modules.Host, b *modules.Builder) error {
	text, err := modules.Render(tmpl, "S15block-http.tmpl", nil)
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: bundle.InitDDir + "/" + h.InitScript, Owner: owner, Mode: 0o755, Unit: h.InitScript,
		Parts: []bundle.Part{bundle.Text(text)}})
	b.Unit(bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: h.InitScript, OnChange: bundle.Start})
	return nil
}
