package netns

// #Netns installs the scripts the service module's system units run on each
// service's network namespace: one pinning the namespace where root enters
// it, and the dhclient script, which dhclient's AppArmor profile is allowed
// to execute.
#Netns: {
	module: "netns"
}
