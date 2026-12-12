package wireguard

// #WireGuardKey is a WireGuard public key: 32 bytes in base64.
#WireGuardKey: =~"^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$"

// #WireGuard receives edge.ports, which a forwarder forwards to the
// service, through WireGuard: a root unit, <name>-wireguard.service, creates
// wg0 in the service's namespace, so it dials the forwarder from the
// service's own macvlan, and routes back through it only what came through
// it. nftables there accepts only edge.ports on wg0: the peer allows any
// source, as viewers' addresses arrive unchanged. The host generates the
// service's key, /etc/wireguard/<name>.key, and keeps it. hl.#Lab derives
// all of it from the forwarder and the lab's wireguard. Needs a macvlan
// network, and carries no edge.domains.
// A service's edge.wireguard.
#WireGuard: {
	// The service's public key, for the forwarder's peer, once its host
	// generated it: the lab's wireguard.keys, from wireguard/<name>.pub,
	// which hl writes once the host reports it.
	publicKey?: #WireGuardKey
	// The service's tunnel addresses.
	address: {
		ipv4: string
		ipv6: string
	}
	// The forwarder.
	peer: {
		publicKey: #WireGuardKey
		// Its public IPv4 and port: a name would be resolved once.
		endpoint: =~"^[0-9.]+:[0-9]+$"
	}
}
