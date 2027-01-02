// Package netns installs what every service's network namespace shares on a
// host: the macvlan capability (modules.Needs) on a platform whose services
// take their addresses with dhclient. hl adds it to hosts whose services, or
// shims, ask for it.
package netns

import (
	"embed"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.RegisterProvider("netns", -20, modules.ProviderFunc(provide))
}

func provide(h modules.HostSpec, reqs []modules.CapabilityRequest) ([]modules.HostModule, error) {
	var shims []string
	if len(h.Shims) > 0 {
		shims = []string{h.Link}
	}
	var macvlan bool
	for _, r := range reqs {
		macvlan = macvlan || r.Needs.Macvlan
	}
	if !macvlan && len(shims) == 0 {
		return nil, nil
	}
	return []modules.HostModule{{Name: "netns", Module: &Netns{Shims: shims}}}, nil
}

// DHCPScript is the dhclient-script of the services' DHCP units. nsenter
// keeps the host's mount namespace, so the stock script's hooks would rewrite
// the host's DNS and NTP configuration. This one only sets the address and
// default route, routes the service's addresses through the host's shim if
// the unit names one in SHIM, and always exits 0 so dhclient never declines
// a lease.
//
// The service's user and the LAN's DHCP server choose those addresses, so the
// script routes only an IPv4 address on the shim's own subnet other than the
// host's gateway, and the IPv6 address SLAAC derives from the service's MAC,
// in MAC, on the shim's own subnet. It records them in shim-routes in
// RUN_DIR, the service's directory under /run/hl, and removes only routes
// recorded there.
const DHCPScript = "/usr/local/sbin/netns-dhclient-script"

// PinScript bind-mounts a service's network and UTS namespaces, taken from
// the PID file its user writes, into a directory root owns, after checking
// the PID names a process of that user outside the host's namespaces. Root's
// units then enter the namespaces by those paths and never trust the PID.
const PinScript = "/usr/local/sbin/netns-pin"

// SELinuxModule holds the rules hl's services need on a host enforcing
// SELinux; semodule names the module after the file.
const SELinuxModule = "/usr/local/share/selinux/hl-netns.cil"

// Shim returns the name of the host's shim on link.
func Shim(link string) string {
	return "shim-" + link
}

var (
	//go:embed netns-dhclient-script
	dhcpScript string
	//go:embed netns-pin
	pinScript string
	//go:embed hl-netns.cil
	selinuxModule string
	//go:embed templates/*.tmpl
	files embed.FS
)

var tmpl = modules.Templates(files)

// Netns installs the scripts the service module's system units run on each
// service's network namespace, following the platform's lsm.
type Netns struct {
	// Shims are the links with a shim: a bridge-mode macvlan through which the
	// host reaches its own services on the link's untagged networks, from
	// hosts.<h>.shims.
	Shims []string
}

// Render adds the scripts, an AppArmor rule letting dhclient run its own on a
// host enforcing AppArmor (the stock profile only allows
// /sbin/dhclient-script), a policy module on a host enforcing SELinux, the
// shims.
func (n *Netns) Render(h modules.Host, b *modules.Builder) error {
	b.Package("isc-dhcp-client")
	b.File(bundle.File{Path: DHCPScript, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(dhcpScript)}})
	b.File(bundle.File{Path: PinScript, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(pinScript)}})
	switch h.Platform.LSM {
	case bundle.AppArmor:
		b.File(bundle.File{Path: "/etc/apparmor.d/local/sbin.dhclient", Owner: modules.RootOwner, Mode: 0o644,
			Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/sbin.dhclient"},
			Parts:   []bundle.Part{bundle.Text(DHCPScript + " mrPUx,\n")}})
	case bundle.SELinux:
		b.Dir(bundle.Dir{Path: "/usr/local/share/selinux", Owner: modules.RootOwner, Mode: 0o755})
		b.File(bundle.File{Path: SELinuxModule, Owner: modules.RootOwner, Mode: 0o644,
			Trigger: []string{"semodule", "-i", SELinuxModule},
			Parts:   []bundle.Part{bundle.Text(selinuxModule)}})
		// Loaded at boot, so ip doesn't try to: the policy denies it
		// loading modules.
		b.File(bundle.File{Path: "/etc/modules-load.d/hl-macvlan.conf", Owner: modules.RootOwner, Mode: 0o644,
			Trigger: []string{"modprobe", "macvlan"},
			Parts:   []bundle.Part{bundle.Text("macvlan\n")}})
	}
	for _, link := range n.Shims {
		if err := renderShim(h, b, link); err != nil {
			return err
		}
	}
	return nil
}

// renderShim adds the shim on link as systemd-networkd, netplan's renderer,
// configures it. The sysctl applies when udev adds the shim, before
// networkd configures it.
func renderShim(h modules.Host, b *modules.Builder, link string) error {
	shim := Shim(link)
	data := map[string]any{"Link": link, "Shim": shim, "Hostname": h.Name + "-shim"}
	reload := []string{"networkctl", "reload"}
	for _, f := range []struct {
		path, tmpl string
		trigger    []string
	}{
		{"/etc/sysctl.d/60-" + shim + ".conf", "shim.sysctl.tmpl", nil},
		{"/etc/systemd/network/50-" + shim + ".netdev", "shim.netdev.tmpl", reload},
		{"/etc/systemd/network/50-" + shim + ".network", "shim.network.tmpl", reload},
		{"/etc/systemd/network/10-netplan-" + link + ".network.d/50-" + shim + ".conf", "shim.conf.tmpl", reload},
	} {
		file := bundle.File{Path: f.path, Owner: modules.RootOwner, Mode: 0o644, Trigger: f.trigger}
		if err := b.Template(file, tmpl, f.tmpl, data); err != nil {
			return err
		}
	}
	return nil
}
