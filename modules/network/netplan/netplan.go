// Package netplan adds VLAN interfaces with netplan. Its options are
// #Netplan in netplan.cue.
package netplan

import (
	"embed"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("network.netplan", func() any { return new(Netplan) })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Netplan mirrors #Netplan.
type Netplan struct {
	Path  string `json:"path"`
	VLANs []VLAN `json:"vlans"`
}

// VLAN is a tagged interface on the host's link, named <link>.<id>.
type VLAN struct {
	ID  int `json:"id"`
	MTU int `json:"mtu,omitempty"`
}

// Render adds the netplan file, applied when it changes. netplan rejects
// files others can read.
func (n *Netplan) Render(h modules.Host, b *modules.Builder) error {
	f := bundle.File{Path: n.Path, Owner: modules.RootOwner, Mode: 0o600, Trigger: []string{"netplan", "apply"}}
	return b.Template(f, tmpl, "vlans.yaml.tmpl", map[string]any{"Link": h.Link, "VLANs": n.VLANs})
}
