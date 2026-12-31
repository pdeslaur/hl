package wireguard

import "net"

// #Forwarder forwards public ports to peers over WireGuard, without
// terminating them: nftables DNATs each port to its peer's tunnel address,
// without masquerading, so peers see viewers' own addresses and reply through
// the tunnel. Its ruleset is the host's whole firewall, the image's iptables
// rules replaced, and it caps what the public interface sends each calendar
// month, in UTC.
//
// The host generates its WireGuard key, /etc/wireguard/wg0.key, before the
// tunnel first starts, and keeps it: the private key never leaves it.
#Forwarder: {
	module: "edge.wireguard.forwarder"
	// The public interface: ports are forwarded from it, and what it sends is
	// capped.
	interface: *"enp0s6" | =~"^[a-z0-9]+$"
	// The host's public key, for its peers, once it has generated it: the
	// lab's wireguard.keys, from wireguard/<host>.pub, which hl writes once
	// the host reports it. hl.#Lab sets it, its
	// address and its peers.
	publicKey?: #WireGuardKey
	// The public IPv4 its peers dial, which hl.#Lab gives them.
	endpoint?:  =~"^[0-9.]+$"
	listenPort: *51820 | int & >0 & <65536
	// The forwarder's own tunnel addresses.
	address: {
		ipv4: string
		ipv6: string
	}
	// The tunnel's peers, by name. A peer without its public key yet, which
	// its host generates on its first apply, is forwarded to but not in the
	// tunnel.
	peers: [string]: {
		publicKey?: #WireGuardKey
		ipv4:       string
		ipv6:       string
	}
	// Ports forwarded to a peer, by protocol and port, each to one peer by
	// name: a port can't be forwarded twice.
	ports: tcp: [=~"^[0-9]+$"]: string
	// A port's peer must be declared: one that isn't is incomplete.
	for _, p in ports.tcp {peers: (p): _}

	// hl.#Lab wires the services it forwards to.
	#exports: wireguard: forwards: tcp: ports.tcp

	// Forwards ports only from the addresses the regional internet registries
	// delegate to these countries, by ISO 3166 code, e.g. "ca": a timer
	// downloads ipverse/country-ip-blocks' lists daily, and every apply too.
	// Until the first download, on the host's first apply, nothing is
	// forwarded; after, a failed download keeps the last list. Without it,
	// ports are forwarded from anywhere.
	allowCountries?: [=~"^[a-z]{2}$", ...=~"^[a-z]{2}$"]
	// GiB the interface sends a month before the forwarder drops the rest.
	egressCap: *9000 | int & >0
	// The IPv4 addresses and CIDRs SSH is accepted from, such as the bastion's
	// subnet.
	sshFrom: [#IPv4Source, ...#IPv4Source]
}

// #IPv4Source is an IPv4 address or CIDR; net.IPCIDR alone takes IPv6 too.
#IPv4Source: =~"^[0-9./]+$" & (net.IPv4 | net.IPCIDR)
