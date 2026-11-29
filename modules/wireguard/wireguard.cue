package wireguard

import "github.com/pdeslaur/hl/schema"

// #WireGuard receives ports a forwarder forwards to the service, through
// WireGuard: a root unit, <name>-wireguard.service, creates wg0 in the
// service's namespace, so it dials the forwarder from the service's own
// macvlan, and routes back through it only what came through it. nftables
// there accepts only the forwarded ports on wg0: the peer allows any source,
// as viewers' addresses arrive unchanged. The host generates the service's
// key, /etc/wireguard/<name>.key, and keeps it. The spec derives all but
// publicKey. Needs a macvlan network.
#WireGuard: {
	// The service's public key, for the forwarder's peer, once its host
	// generated it: sudo wg pubkey </etc/wireguard/<name>.key.
	publicKey?: schema.#WireGuardKey
	// The service's tunnel addresses.
	address: {
		ipv4: string
		ipv6: string
	}
	// The forwarder.
	peer: {
		publicKey: schema.#WireGuardKey
		// Its public IPv4 and port: a name would be resolved once.
		endpoint: =~"^[0-9.]+:[0-9]+$"
	}
	// The ports forwarded to the service, the only ones open on wg0.
	ports: [int, ...int]
}
