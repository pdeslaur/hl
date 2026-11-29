package schema

// #Network is a network services run on, declared by its kind.
#Network: {
	// A macvlan on the link of the host a service runs on: without a vlan,
	// on the link untagged; with one, on the VLAN interface <link>.<vlan>.
	// Each service on it gets a MAC of its own, derived from its uid, and its
	// address by DHCP.
	macvlan: {
		vlan?: int & >0 & <4095
		mtu?:  int & >=576 & <=9000
	}
}
