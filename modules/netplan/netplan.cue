package netplan

// #Netplan adds a VLAN interface for each tagged network, applied with
// netplan apply when the file changes. Adding VLANs leaves eth0's address,
// and the SSH connection, alone.
#Netplan: {
	module: "netplan"
	path:   *"/etc/netplan/60-vlans.yaml" | =~"^/etc/netplan/[0-9a-z-]+\\.yaml$"
	vlans: [...{
		id:   int & >0 & <4095
		link: string
		mtu?: int
	}]
}
