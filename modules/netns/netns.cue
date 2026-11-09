package netns

// #Netns installs the dhclient script the service module's DHCP units run in
// each service's network namespace, and lets dhclient's AppArmor profile
// execute it.
#Netns: {
	module: "netns"
}
