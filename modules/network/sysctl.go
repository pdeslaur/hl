package network

import (
	"fmt"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// SysctlPath is the file holding the VLAN interfaces' kernel settings.
const SysctlPath = "/etc/sysctl.d/60-vlans.conf"

// AddSysctls adds the kernel settings keeping the host off the VLANs its
// interfaces carry. Without an address of its own, an interface still takes
// traffic for the host's other addresses: it answers ARP for them, and accepts
// IPv6, and IPv4 when nothing sets rp_filter. The services' macvlans have
// settings of their own.
//
// udev applies the file to each interface as it appears, at boot or when a
// renderer adds it. The trigger applies it to those already there, and -e
// skips the others.
func AddSysctls(h modules.Host, b *modules.Builder, vlans []modules.VLAN) {
	var conf strings.Builder
	conf.WriteString("# The host answers no ARP and accepts no IPv4 or IPv6 on its services' VLANs.\n")
	for _, v := range vlans {
		// Separated by slashes, as the interface's name has a dot.
		name := fmt.Sprintf("%s.%d", h.Link, v.ID)
		fmt.Fprintf(&conf, "net/ipv4/conf/%s/arp_ignore = 8\n", name)
		fmt.Fprintf(&conf, "net/ipv4/conf/%s/rp_filter = 1\n", name)
		fmt.Fprintf(&conf, "net/ipv6/conf/%s/disable_ipv6 = 1\n", name)
	}
	b.File(bundle.File{Path: SysctlPath, Owner: modules.RootOwner, Mode: 0o644,
		Trigger: []string{"sysctl", "-e", "-p", SysctlPath},
		Parts:   []bundle.Part{bundle.Text(conf.String())}})
}
