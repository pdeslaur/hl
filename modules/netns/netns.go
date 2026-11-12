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

// PinScript bind-mounts a service's network and UTS namespaces, taken from
// the PID file its user writes, into a directory root owns, after checking
// the PID names a process of that user outside the host's namespaces. Root's
// units then enter the namespaces by those paths and never trust the PID.
const PinScript = "/usr/local/sbin/netns-pin"

var (
	//go:embed netns-dhclient-script
	dhcpScript string
	//go:embed netns-pin
	pinScript string
)

// Netns mirrors #Netns.
type Netns struct{}

// Render adds the scripts and an AppArmor rule letting dhclient run its own:
// the stock profile only allows /sbin/dhclient-script.
func (*Netns) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("isc-dhcp-client")
	b.File(bundle.File{Path: DHCPScript, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(dhcpScript)}})
	b.File(bundle.File{Path: PinScript, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(pinScript)}})
	b.File(bundle.File{Path: "/etc/apparmor.d/local/sbin.dhclient", Owner: "root:root", Mode: 0o644,
		Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/sbin.dhclient"},
		Parts:   []bundle.Part{bundle.Text(DHCPScript + " mrPUx,\n")}})
	return nil
}
