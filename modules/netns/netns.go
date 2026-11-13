// Package netns installs what every service's network namespace shares on a
// host. Its options are #Netns in netns.cue.
package netns

import (
	"embed"
	"text/template"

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

// Shim returns the name of the host's shim on link.
func Shim(link string) string {
	return "shim-" + link
}

var (
	//go:embed netns-dhclient-script
	dhcpScript string
	//go:embed netns-pin
	pinScript string
	//go:embed *.tmpl
	files embed.FS
)

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

// Netns mirrors #Netns.
type Netns struct {
	Shims []string `json:"shims"`
}

// Render adds the scripts, an AppArmor rule letting dhclient run its own (the
// stock profile only allows /sbin/dhclient-script), and the shims.
func (n *Netns) Render(h modules.Host, b *modules.Builder) error {
	b.Package("isc-dhcp-client")
	b.File(bundle.File{Path: DHCPScript, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(dhcpScript)}})
	b.File(bundle.File{Path: PinScript, Owner: "root:root", Mode: 0o755, Parts: []bundle.Part{bundle.Text(pinScript)}})
	b.File(bundle.File{Path: "/etc/apparmor.d/local/sbin.dhclient", Owner: "root:root", Mode: 0o644,
		Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/sbin.dhclient"},
		Parts:   []bundle.Part{bundle.Text(DHCPScript + " mrPUx,\n")}})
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
		text, err := modules.Render(tmpl, f.tmpl, data)
		if err != nil {
			return err
		}
		b.File(bundle.File{Path: f.path, Owner: "root:root", Mode: 0o644, Trigger: f.trigger,
			Parts: []bundle.Part{bundle.Text(text)}})
	}
	return nil
}
