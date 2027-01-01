// Package jetkvm holds modules specific to JetKVM devices. Their options are
// in jetkvm.cue.
package jetkvm

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/hl/bundle"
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
func (t *TLS) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.InitD {
		return fmt.Errorf("devices.jetkvm.tls doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	return b.Template(bundle.File{Path: t.Hook, Owner: modules.RootOwner, Mode: 0o755}, tmpl, "install-cert.tmpl", map[string]string{
		"TLSDir":    "/userdata/jetkvm/tls",
		"KVMConfig": "/userdata/kvm_config.json",
	})
}

// BlockHTTP mirrors #BlockHTTP.
type BlockHTTP struct {
	InitScript string `json:"initScript"`
}

// Render adds the init script. It implements start, which replaces the rules,
// and status, but not restart, so a change starts it again.
func (m *BlockHTTP) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.InitD {
		return fmt.Errorf("devices.jetkvm.blockHTTP doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	f := bundle.File{Path: bundle.InitDDir + "/" + m.InitScript, Owner: modules.RootOwner, Mode: 0o755, Unit: m.InitScript}
	if err := b.Template(f, tmpl, "S15block-http.tmpl", nil); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: m.InitScript, OnChange: bundle.Start})
	return nil
}
