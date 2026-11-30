package schema

// #WireGuard is the lab's tunnels between forwarders and the services they
// forward ports to: a service's tunnel addresses come from its uid under
// the prefixes, as its MAC does, and a forwarder's are the prefixes' first.
#WireGuard: {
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
