package schema

// #Network is a macvlan network. Without a vlan it uses link untagged;
// with one, the VLAN interface <link>.<vlan>.
#Network: {
	vlan?: int & >0 & <4095
	mtu?:  int & >=576 & <=9000
	link:  *"eth0" | string
}
