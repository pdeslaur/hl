// Package jetkvm holds modules specific to JetKVM devices. Their options are
// in jetkvm.cue.
package jetkvm

import (
	"embed"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("devices.jetkvm.tls", func() any { return new(TLS) })
	modules.Register("devices.jetkvm.blockHTTP", func() any { return new(BlockHTTP) })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// TLS mirrors #TLS.
type TLS struct {
	Hook string `json:"hook"`
}

// Render adds the deploy hook. lego reads it on each run, so changing it
// restarts nothing.
func (t *TLS) Render(_ modules.Host, b *modules.Builder) error {
	return b.Template(bundle.File{Path: t.Hook, Owner: modules.RootOwner, Mode: 0o755}, tmpl, "install-cert.tmpl", map[string]string{
		"TLSDir":    "/userdata/jetkvm/tls",
		"KVMConfig": "/userdata/kvm_config.json",
	})
}

// BlockHTTP mirrors #BlockHTTP.
type BlockHTTP struct {
	InitScript string `json:"initScript"`
}

// Render adds the init script. It only knows start, which replaces the rules,
// so a change starts it again rather than restarting it.
func (h *BlockHTTP) Render(_ modules.Host, b *modules.Builder) error {
	f := bundle.File{Path: bundle.InitDDir + "/" + h.InitScript, Owner: modules.RootOwner, Mode: 0o755, Unit: h.InitScript}
	if err := b.Template(f, tmpl, "S15block-http.tmpl", nil); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: h.InitScript, OnChange: bundle.Start})
	return nil
}
