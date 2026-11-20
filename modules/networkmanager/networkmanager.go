// Package networkmanager adds VLAN interfaces with NetworkManager. Its options
// are #NetworkManager in networkmanager.cue.
package networkmanager

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Dir holds NetworkManager's connection files.
const Dir = "/etc/NetworkManager/system-connections"

// NetworkManager mirrors #NetworkManager.
type NetworkManager struct {
	VLANs []VLAN `json:"vlans"`
}

// VLAN is a tagged interface named <link>.<id>.
type VLAN struct {
	ID   int    `json:"id"`
	Link string `json:"link"`
	MTU  int    `json:"mtu,omitempty"`
}

// Name is the VLAN's interface, and its connection's id.
func (v VLAN) Name() string { return fmt.Sprintf("%s.%d", v.Link, v.ID) }

// Render adds a connection file per VLAN, loaded and brought up when it
// changes. NetworkManager ignores connection files others can read.
func (n *NetworkManager) Render(_ modules.Host, b *modules.Builder) error {
	for _, v := range n.VLANs {
		path := Dir + "/" + v.Name() + ".nmconnection"
		f := bundle.File{Path: path, Owner: modules.RootOwner, Mode: 0o600,
			Trigger: []string{"sh", "-c", fmt.Sprintf("nmcli connection load %s && nmcli connection up %s", path, v.Name())}}
		if err := b.Template(f, tmpl, "vlan.nmconnection.tmpl", v); err != nil {
			return err
		}
	}
	return nil
}
