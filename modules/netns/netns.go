// Package netns installs what every service's network namespace shares on a
// host. Its options are #Netns in netns.cue.
package netns

import (
	"embed"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

// DHCPScript is the dhclient-script of the services' DHCP units. nsenter
// keeps the host's mount namespace, so the stock script's hooks would rewrite
// the host's DNS and NTP configuration. This one only sets the address and
// default route, routes the service's addresses through the host's shim if
// the unit names one in SHIM, and always exits 0 so dhclient never declines
// a lease.
const DHCPScript = "/usr/local/sbin/netns-dhclient-script"

// PinScript bind-mounts a service's network and UTS namespaces, taken from
// the PID file its user writes, into a directory root owns, after checking
// the PID names a process of that user outside the host's namespaces. Root's
// units then enter the namespaces by those paths and never trust the PID.
const PinScript = "/usr/local/sbin/netns-pin"

// SELinuxModule holds the rules hl's services need on a host enforcing
// SELinux; semodule names the module after the file.
const SELinuxModule = "/usr/local/share/selinux/hl-netns.cil"

// CredentialsScript decrypts a service's credential, sealed to the host's
// TPM, into a file in memory only one of its containers' users reads.
const CredentialsScript = "/usr/local/sbin/hl-credentials"

// Shim returns the name of the host's shim on link.
func Shim(link string) string {
	return "shim-" + link
}

var (
	//go:embed netns-dhclient-script
	dhcpScript string
	//go:embed netns-pin
	pinScript string
	//go:embed hl-credentials
	credentialsScript string
	//go:embed hl-netns.cil
	selinuxModule string
	//go:embed *.tmpl
	files embed.FS
)

var tmpl = modules.Templates(files)

// Netns mirrors #Netns.
type Netns struct {
	Shims    []string `json:"shims"`
	AppArmor bool     `json:"apparmor"`
	SELinux  bool     `json:"selinux"`
}

// Render adds the scripts, an AppArmor rule letting dhclient run its own on a
// host with AppArmor (the stock profile only allows /sbin/dhclient-script), a
// policy module on a host with SELinux, the shims, and masks for podman's API.
func (n *Netns) Render(h modules.Host, b *modules.Builder) error {
	b.Package("isc-dhcp-client")
	// Mask podman's API in every user's manager: nothing uses it, and Debian
	// starts it whenever a manager starts, both directly and through its
	// socket, which sometimes fails. Masked here rather than in each service
	// user's own units, which can't exist before lingering starts that user's
	// manager. An empty unit file is masked.
	for _, u := range []string{"podman.socket", "podman.service"} {
		b.File(bundle.File{Path: "/etc/systemd/user/" + u, Owner: modules.RootOwner, Mode: 0o644})
	}
	b.File(bundle.File{Path: DHCPScript, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(dhcpScript)}})
	b.File(bundle.File{Path: PinScript, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(pinScript)}})
	b.File(bundle.File{Path: CredentialsScript, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(credentialsScript)}})
	if n.AppArmor {
		b.File(bundle.File{Path: "/etc/apparmor.d/local/sbin.dhclient", Owner: modules.RootOwner, Mode: 0o644,
			Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/sbin.dhclient"},
			Parts:   []bundle.Part{bundle.Text(DHCPScript + " mrPUx,\n")}})
	}
	if n.SELinux {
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
