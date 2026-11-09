// Package netns installs what every service's network namespace shares on a
// host. Its options are #Netns in netns.cue.
package netns

import (
	_ "embed"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

// DHCPScript is the dhclient-script of the services' DHCP units. nsenter
// keeps the host's mount namespace, so the stock script's hooks would rewrite
// the host's DNS and NTP configuration. This one only sets the address and
// default route, and always exits 0 so dhclient never declines a lease.
const DHCPScript = "/usr/local/sbin/netns-dhclient-script"

//go:embed netns-dhclient-script
var script string

// Netns mirrors #Netns.
type Netns struct{}

// Render adds the script and an AppArmor rule letting dhclient run it: the
// stock profile only allows /sbin/dhclient-script.
func (*Netns) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("isc-dhcp-client")
	b.File(bundle.File{Path: DHCPScript, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(script)}})
	b.File(bundle.File{Path: "/etc/apparmor.d/local/sbin.dhclient", Owner: "root:root", Mode: 0o644,
		Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/sbin.dhclient"},
		Parts:   []bundle.Part{bundle.Text(DHCPScript + " mrPUx,\n")}})
	return nil
}
