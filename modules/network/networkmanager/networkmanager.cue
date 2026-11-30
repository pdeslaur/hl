package networkmanager

// #NetworkManager adds a VLAN interface on the host's link for each tagged
// network, as a NetworkManager connection, loaded and brought up when its file changes.
// The link's own connection, and the SSH session, are left alone. The VLANs
// carry the services' macvlans and take no address themselves. A VLAN
// removed here keeps its connection until `nmcli connection reload`.
#NetworkManager: {
	module: "network.networkmanager"
	vlans: [...{
		id:   int & >0 & <4095
		mtu?: int
	}]
}
