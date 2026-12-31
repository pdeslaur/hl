package wireguard

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// Forwarder mirrors #Forwarder: a host forwarding public ports to peers over
// WireGuard, its nftables ruleset the host's whole firewall. It is the
// other end of edge.wireguard, a host module of its own.
type Forwarder struct {
	Interface string `json:"interface"`
	// PublicKey is for the spec, which gives it to the peers.
	PublicKey string `json:"publicKey,omitempty"`
	// Endpoint is for the spec, which gives it to the peers.
	Endpoint   string          `json:"endpoint,omitempty"`
	ListenPort int             `json:"listenPort"`
	Address    Address         `json:"address"`
	Peers      map[string]Peer `json:"peers"`
	Ports      Ports           `json:"ports"`
	EgressCap  int             `json:"egressCap"`
	SSHFrom    []string        `json:"sshFrom"`
	// AllowCountries are ISO 3166 codes, empty for anywhere.
	AllowCountries []string `json:"allowCountries,omitempty"`
}

// Address is a pair of tunnel addresses.
type Address struct {
	IPv4 string `json:"ipv4"`
	IPv6 string `json:"ipv6"`
}

// Peer is a WireGuard peer, a destination of forwarded ports.
type Peer struct {
	PublicKey string `json:"publicKey,omitempty"`
	IPv4      string `json:"ipv4"`
	IPv6      string `json:"ipv6"`
}

// Ports are the forwarded ports, each to a peer by name.
type Ports struct {
	TCP map[string]string `json:"tcp"`
}

const (
	firewall  = "forwarder-firewall.service"
	countries = "forwarder-countries.service"
	wgQuick   = "wg-quick@wg0.service"
	script    = "/usr/local/sbin/forwarder-firewall"
	// countriesScript calls script, by its path, to reload the firewall.
	countriesScript = "/usr/local/sbin/forwarder-countries"
	// key is the host's WireGuard private key, which it generates and hl
	// never writes.
	key = "/etc/wireguard/wg0.key"
)

// forward is a port forwarded to a peer's addresses.
type forward struct {
	Proto, Port, Peer, IPv4, IPv6 string
}

// Render adds WireGuard, the firewall and the timers keeping its egress
// quota, then the sysctls turning forwarding on.
func (f *Forwarder) Render(h modules.Host, b *modules.Builder) error {
	b.Package("wireguard-tools", "nftables")
	// Its public key, for its peers, which hl writes to the spec.
	b.PublicKey(bundle.PublicKey{Name: "wireguard/" + h.Name + ".pub", Kind: bundle.WireGuard, Path: key})
	if len(f.AllowCountries) > 0 {
		b.Package("curl")
	}
	system := bundle.Manager{Init: bundle.Systemd}

	// The image loads its iptables rules at boot, before the forwarder's
	// ruleset replaces them; empty, they leave nothing between the two.
	if err := b.Template(bundle.File{Path: "/etc/iptables/rules.v4", Owner: modules.RootOwner, Mode: 0o644},
		tmpl, "forwarder-rules.v4.tmpl", nil); err != nil {
		return err
	}

	var forwards []forward
	ports := slices.SortedFunc(maps.Keys(f.Ports.TCP), func(a, b string) int {
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return x - y
	})
	for _, port := range ports {
		name := f.Ports.TCP[port]
		p := f.Peers[name]
		forwards = append(forwards, forward{Proto: "tcp", Port: port, Peer: name, IPv4: p.IPv4, IPv6: p.IPv6})
	}
	if err := b.Template(bundle.File{Path: "/etc/forwarder/ruleset.nft", Owner: modules.RootOwner, Mode: 0o644, Unit: firewall},
		tmpl, "forwarder-ruleset.nft.tmpl", map[string]any{
			"Interface":    f.Interface,
			"ListenPort":   f.ListenPort,
			"EgressCapMiB": f.EgressCap * 1024, // nft has no gbytes
			"SSHFrom":      strings.Join(f.SSHFrom, ", "),
			"Forwards":     forwards,
			"Countries":    strings.Join(f.AllowCountries, " "),
		}); err != nil {
		return err
	}
	// What the script loads instead when the ruleset fails and none is live.
	if err := b.Template(bundle.File{Path: "/etc/forwarder/fallback.nft", Owner: modules.RootOwner, Mode: 0o644, Unit: firewall},
		tmpl, "forwarder-fallback.nft.tmpl", nil); err != nil {
		return err
	}
	if err := b.Template(bundle.File{Path: "/etc/forwarder/ssh-from", Owner: modules.RootOwner, Mode: 0o644, Unit: firewall},
		tmpl, "forwarder-ssh-from.tmpl", f.SSHFrom); err != nil {
		return err
	}
	text, err := files.ReadFile("forwarder-firewall")
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: script, Owner: modules.RootOwner, Mode: 0o755, Unit: firewall,
		Parts: []bundle.Part{bundle.Text(string(text))}})
	units := []struct{ name, unit string }{
		{"forwarder-firewall.service.tmpl", firewall},
		{"forwarder-egress-save.service.tmpl", "forwarder-egress-save.service"},
		{"forwarder-egress-save.timer.tmpl", "forwarder-egress-save.timer"},
		{"forwarder-egress-reset.service.tmpl", "forwarder-egress-reset.service"},
		{"forwarder-egress-reset.timer.tmpl", "forwarder-egress-reset.timer"},
	}
	for _, u := range units {
		file := bundle.File{Path: "/etc/systemd/system/" + u.unit, Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		if strings.HasSuffix(u.unit, ".timer") || u.unit == firewall {
			file.Unit = u.unit
		}
		if err := b.Template(file, tmpl, u.name, map[string]string{"Script": script}); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: firewall, OnChange: bundle.Restart, Enable: true})
	b.Unit(bundle.Unit{Manager: system, Name: "forwarder-egress-save.timer", OnChange: bundle.Start, Enable: true})
	b.Unit(bundle.Unit{Manager: system, Name: "forwarder-egress-reset.timer", OnChange: bundle.Start, Enable: true})
	if err := f.renderCountries(b, system); err != nil {
		return err
	}

	// WireGuard, whose routes to each peer's addresses wg-quick adds from
	// AllowedIPs. A change restarts it, dropping the tunnel for a moment.
	if err := b.Template(bundle.File{Path: "/etc/systemd/system/" + wgQuick + ".d/key.conf", Owner: modules.RootOwner,
		Mode: 0o644, Unit: wgQuick, Reloads: &system}, tmpl, "forwarder-wg-quick-key.conf.tmpl", map[string]string{"Key": key}); err != nil {
		return err
	}
	if err := b.Template(bundle.File{Path: "/etc/wireguard/wg0.conf", Owner: modules.RootOwner, Mode: 0o600, Unit: wgQuick},
		tmpl, "forwarder-wg0.conf.tmpl", map[string]any{
			"ListenPort": f.ListenPort,
			"Address":    f.Address,
			"Key":        key,
			"Peers":      slices.Sorted(maps.Keys(f.Peers)),
			"PeerOf":     f.Peers,
		}); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: wgQuick, OnChange: bundle.Restart, Enable: true})

	// Triggers run before units: on a first apply, forwarding is on before
	// the ruleset loads, while the image's rules still reject forwarding.
	return b.Template(bundle.File{Path: "/etc/sysctl.d/60-forwarder.conf", Owner: modules.RootOwner, Mode: 0o644,
		Trigger: []string{"sysctl", "-p", "/etc/sysctl.d/60-forwarder.conf"}},
		tmpl, "forwarder-sysctl.conf.tmpl", map[string]string{"Interface": f.Interface})
}

// renderCountries adds the script and timer keeping the list of addresses
// the ruleset forwards ports from, when AllowCountries limits them. The
// service downloads the list on every apply too: the first, before which the
// ruleset forwards nothing, and one for countries just changed.
func (f *Forwarder) renderCountries(b *modules.Builder, system bundle.Manager) error {
	if len(f.AllowCountries) == 0 {
		return nil
	}
	text, err := files.ReadFile("forwarder-countries")
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: countriesScript, Owner: modules.RootOwner, Mode: 0o755, Unit: countries,
		Parts: []bundle.Part{bundle.Text(string(text))}})
	data := map[string]string{"Script": countriesScript, "Countries": strings.Join(f.AllowCountries, " ")}
	for _, unit := range []string{countries, "forwarder-countries.timer"} {
		file := bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Unit: unit, Reloads: &system}
		if err := b.Template(file, tmpl, unit+".tmpl", data); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: countries, OnChange: bundle.Start})
	b.Unit(bundle.Unit{Manager: system, Name: "forwarder-countries.timer", OnChange: bundle.Start, Enable: true})
	return nil
}
