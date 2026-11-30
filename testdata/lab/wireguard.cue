package lab

import "strconv"

// The tunnels between forwarders and the services they forward ports to, as
// homelab/wireguard.cue wires them: a forwarder names the services in its
// ports and takes their peers from here, and each of them gets the forwarder
// as its peer. Tunnel addresses come from the service's uid, as its MAC does.
_wireguard: {
	ipv4: "10.99"
	ipv6: "fd00:99"
	// A forwarder's own addresses.
	forwarder: {
		ipv4: "\(_wireguard.ipv4).0.1"
		ipv6: "\(_wireguard.ipv6)::1"
	}
	// Each service as a forwarder's peer: its addresses, and its public key
	// once its host generated it.
	peer: {
		for name, s in services {
			(name): {
				ipv4: "\(_wireguard.ipv4).\(div(s.uid, 256)).\(mod(s.uid, 256))"
				ipv6: "\(_wireguard.ipv6)::\(strconv.FormatInt(s.uid, 16))"
				if s.edge.wireguard.publicKey != _|_ {
					publicKey: s.edge.wireguard.publicKey
				}
			}
		}
	}
}

// The forwarder of each forwarded service: one forwarding a service another
// already forwards conflicts here.
_forwarderOf: {
	for h, host in hosts if host.modules.forwarder != _|_
	for _, svc in host.modules.forwarder.ports.tcp {(svc): h}
}

for svc, h in _forwarderOf {
	let fw = hosts[h].modules.forwarder
	services: (svc): edge: {
		ports: [for port, s in fw.ports.tcp if s == svc {strconv.Atoi(port)}]
		wireguard: {
			address: {
				ipv4: _wireguard.peer[svc].ipv4
				ipv6: _wireguard.peer[svc].ipv6
			}
			peer: {
				publicKey: fw.publicKey
				endpoint:  "\(fw.endpoint):\(fw.listenPort)"
			}
		}
	}
}
