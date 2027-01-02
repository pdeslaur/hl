// Package networkmanager adds VLAN interfaces with NetworkManager, on hosts
// whose platform's netconfig is networkmanager, for the tagged networks
// their services and hosts.<h>.vlans ask for.
package networkmanager

import (
	"embed"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network"
)

func init() {
	network.Register("networkmanager", func(vs []modules.VLAN) modules.Module { return &NetworkManager{VLANs: vs} })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Dir holds NetworkManager's connection files.
const Dir = "/etc/NetworkManager/system-connections"

// NetworkManager adds a VLAN interface on the host's link for each of
// VLANs, without an address of its own, and network.AddSysctls keeps the
// host's other addresses off them too.
type NetworkManager struct {
	VLANs []modules.VLAN
}

// Render adds the VLANs' kernel settings and a connection file per VLAN,
// loaded and brought up when it changes. NetworkManager ignores connection
// files others can read.
func (n *NetworkManager) Render(h modules.Host, b *modules.Builder) error {
	if err := network.Check(h, n.VLANs); err != nil {
		return err
	}
	network.AddSysctls(h, b, n.VLANs)
	for _, v := range n.VLANs {
		// The interface, and its connection's id.
		name := network.Interface(h.Link, v.ID)
		path := Dir + "/" + name + ".nmconnection"
		f := bundle.File{Path: path, Owner: modules.RootOwner, Mode: 0o600,
			Trigger:    []string{"sh", "-c", `nmcli connection load "$1" && nmcli connection up id "$2"`, "_", path, name},
			Interfaces: []string{name}}
		data := map[string]any{"Name": name, "Link": h.Link, "ID": v.ID, "MTU": v.MTU}
		if err := b.Template(f, tmpl, "vlan.nmconnection.tmpl", data); err != nil {
			return err
		}
	}
	return nil
}
