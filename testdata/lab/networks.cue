package lab

networks: {
	dmz: macvlan: vlan: 10
	vpn: macvlan: {vlan: 20, mtu: 1384}
	identity: macvlan: vlan: 30
	lan: macvlan: {}
	// The host's own namespace.
	hostnet: host: {}
}
