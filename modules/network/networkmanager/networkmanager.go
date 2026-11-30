// Package networkmanager adds VLAN interfaces with NetworkManager. Its options
// are #NetworkManager in networkmanager.cue.
package networkmanager

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("network.networkmanager", func() any { return new(NetworkManager) })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Dir holds NetworkManager's connection files.
const Dir = "/etc/NetworkManager/system-connections"

// NetworkManager mirrors #NetworkManager.
type NetworkManager struct {
	VLANs []VLAN `json:"vlans"`
}

// VLAN is a tagged interface on the host's link, named <link>.<id>.
type VLAN struct {
	ID  int `json:"id"`
	MTU int `json:"mtu,omitempty"`
}

// Render adds a connection file per VLAN, loaded and brought up when it
// changes. NetworkManager ignores connection files others can read.
func (n *NetworkManager) Render(h modules.Host, b *modules.Builder) error {
	for _, v := range n.VLANs {
		// The interface, and its connection's id.
		name := fmt.Sprintf("%s.%d", h.Link, v.ID)
		path := Dir + "/" + name + ".nmconnection"
		f := bundle.File{Path: path, Owner: modules.RootOwner, Mode: 0o600,
			Trigger: []string{"sh", "-c", fmt.Sprintf("nmcli connection load %s && nmcli connection up %s", path, name)}}
		data := map[string]any{"Name": name, "Link": h.Link, "ID": v.ID, "MTU": v.MTU}
		if err := b.Template(f, tmpl, "vlan.nmconnection.tmpl", data); err != nil {
			return err
		}
	}
	return nil
}
