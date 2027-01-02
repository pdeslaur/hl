// Package netplan adds VLAN interfaces with netplan, on hosts whose
// platform's netconfig is netplan, for the tagged networks their services
// and hosts.<h>.vlans ask for.
package netplan

import (
	"embed"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network"
)

func init() {
	network.Register("netplan", func(vs []modules.VLAN) modules.Module { return &Netplan{VLANs: vs} })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Path is netplan's file holding the VLANs.
const Path = "/etc/netplan/60-vlans.yaml"

// Netplan adds a VLAN interface on the host's link for each of VLANs,
// applied with netplan apply when the file changes. Adding VLANs leaves the
// link's address, and the SSH connection, alone. The VLANs carry the
// services' macvlans and take no address themselves, not even link-local or
// SLAAC: the host would otherwise sit on every VLAN, its SSH reachable from
// each one's services without crossing the firewall. network.AddSysctls
// keeps the host's other addresses off them too.
type Netplan struct {
	VLANs []modules.VLAN
}

// Render adds the VLANs' kernel settings and the netplan file, applied when
// it changes. netplan rejects files others can read.
func (n *Netplan) Render(h modules.Host, b *modules.Builder) error {
	if err := network.Check(h, n.VLANs); err != nil {
		return err
	}
	network.AddSysctls(h, b, n.VLANs)
	f := bundle.File{Path: Path, Owner: modules.RootOwner, Mode: 0o600, Trigger: []string{"netplan", "apply"}}
	for _, v := range n.VLANs {
		f.Interfaces = append(f.Interfaces, network.Interface(h.Link, v.ID))
	}
	return b.Template(f, tmpl, "vlans.yaml.tmpl", map[string]any{"Link": h.Link, "VLANs": n.VLANs})
}
