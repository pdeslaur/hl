package schema

// #Network is a macvlan network. Without a vlan it uses link untagged;
// with one, the VLAN interface <link>.<vlan>.
#Network: {
	vlan?: int & >0 & <4095
	mtu?:  int & >=576 & <=9000
	link:  *"eth0" | string
	// How long Caddy waits after writing an ACME challenge's TXT record
	// before looking for it, on a network whose DNS answers lag behind the
	// zone's (a VPN's resolver, which caches). Without it, Caddy asks the
	// zone's nameservers right away.
	acmePropagationDelay?: =~"^[0-9]+[smh]$"
}
