package schema

// #Network is a macvlan network on the link of the host a service runs on:
// without a vlan, on the link untagged; with one, on the VLAN interface
// <link>.<vlan>.
#Network: {
	vlan?: int & >0 & <4095
	mtu?:  int & >=576 & <=9000
}
