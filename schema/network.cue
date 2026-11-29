package schema

// #Network is a network services run on, declared by its kind. Each kind
// excludes the others' fields itself: in a spec embedding hl.#Lab, CUE
// doesn't close the disjuncts, and {macvlan: {}} would match the host's too.
#Network: {
	// A macvlan on the link of the host a service runs on: without a vlan,
	// on the link untagged; with one, on the VLAN interface <link>.<vlan>.
	// Each service on it gets a MAC of its own, derived from its uid, and its
	// address by DHCP.
	macvlan: {
		vlan?: int & >0 & <4095
		mtu?:  int & >=576 & <=9000
	}
	host?: _|_
} | {
	// The host's own network namespace, shared with the host and every
	// service on it, as a VPN client like Tailscale needs to reach the
	// host's routes and devices.
	host: {}
	macvlan?: _|_
}
