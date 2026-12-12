package wireguard

import "strconv"

// #Lab is the lab's tunnels between forwarders and the services they forward
// ports to: a service's tunnel addresses come from its uid under the
// prefixes, as its MAC does, and a forwarder's are the prefixes' first.
#Lab: {
	// The first two octets of the IPv4 addresses.
	ipv4: *"10.99" | =~"^[0-9]{1,3}\\.[0-9]{1,3}$"
	// The IPv6 prefix, the first 48 bits of a unique local address the lab
	// draws at random, such as "fd9a:ed12:1144".
	ipv6: =~"^fd[0-9a-f]{2}(:[0-9a-f]{1,4}){1,2}$"
	// The public keys of forwarders, by host, and of forwarded services, by
	// service, which their hosts generate and keep the private keys of: hl
	// reads them from wireguard/<name>.pub under the spec.
	keys: [string]: #WireGuardKey
}

// #LabWiring wires the lab's WireGuard forwarders (hosts' modules exporting
// schema.#Exports.wireguard) and the services whose ports they forward: each
// service's tunnel addresses from its uid, a forwarder's the prefixes' first,
// and both ends' keys from wireguard.keys.
#LabWiring: {
	hosts: [string]:    _
	services: [string]: _
	wireguard?: _
	let _wg = wireguard

	// A service forwarded by two forwarders conflicts here.
	_forwarderOf: {for h, host in hosts for mn, m in host.modules for _, svc in *m.#exports.wireguard.forwards.tcp | {} {
		(svc): {host: h, module: mn}
	}}
	if wireguard != _|_ {
		_wgForwarder: {
			ipv4: "\(_wg.ipv4).0.1"
			ipv6: "\(_wg.ipv6)::1"
		}
		_wgPeer: {for n, s in services {(n): {
			ipv4: "\(_wg.ipv4).\(div(s.uid, 256)).\(mod(s.uid, 256))"
			ipv6: "\(_wg.ipv6)::\(strconv.FormatInt(s.uid, 16))"
		}}}
		for svc, f in _forwarderOf {
			let fw = hosts[f.host].modules[f.module]
			services: (svc): edge: {
				ports: [for port, s in fw.#exports.wireguard.forwards.tcp if s == svc {strconv.Atoi(port)}]
				wireguard: {
					address: _wgPeer[svc]
					peer: endpoint: "\(fw.endpoint):\(fw.listenPort)"
					if _wg.keys[f.host] != _|_ {peer: publicKey: _wg.keys[f.host]}
					if _wg.keys[svc] != _|_ {publicKey: *_wg.keys[svc] | _}
				}
			}
			hosts: (f.host): modules: (f.module): {
				address: _wgForwarder
				if _wg.keys[f.host] != _|_ {publicKey: *_wg.keys[f.host] | _}
				peers: (svc): {
					_wgPeer[svc]
					if _wg.keys[svc] != _|_ {publicKey: _wg.keys[svc]}
				}
			}
		}
	}
}
