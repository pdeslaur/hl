package netplan

// #Netplan adds a VLAN interface on the host's link for each tagged network,
// applied with netplan apply when the file changes. Adding VLANs leaves the
// link's address, and the SSH connection, alone. The VLANs carry the services' macvlans and
// take no address themselves, not even link-local or SLAAC: the host would
// otherwise sit on every VLAN, its SSH and Cockpit reachable from each
// one's services without crossing the firewall.
#Netplan: {
	module: "netplan"
	path:   *"/etc/netplan/60-vlans.yaml" | =~"^/etc/netplan/[0-9a-z-]+\\.yaml$"
	vlans: [...{
		id:   int & >0 & <4095
		mtu?: int
	}]
}
