package netns

// #Netns installs the scripts the service module's system units run on each
// service's network namespace: one pinning the namespace where root enters
// it, and the dhclient script, which dhclient's AppArmor profile is allowed
// to execute. It also masks podman's API, which no service uses, in every
// user's systemd manager.
#Netns: {
	module: "netns"
	// Links, such as "eth0", that get a shim: a bridge-mode macvlan the host
	// reaches its own services' macvlans on that link through, which the link
	// itself can't. It takes its own addresses, by DHCP and SLAAC, without a
	// default route, and the dhclient script of each service on the link
	// routes the service's addresses through it. The link's netplan id must
	// be its name: the shim attaches through a drop-in for netplan's file.
	shims: *[] | [...string]
	// Adds the rule letting dhclient run the script, for a host confining it
	// with AppArmor, as Debian does.
	apparmor: *true | bool
	// Adds a policy module, loaded with semodule, giving the tools that set
	// up the services' namespaces their capabilities in them, and containers
	// the SPIRE agent's socket, for a host enforcing SELinux, as MicroOS does.
	// It also loads macvlan at boot, which the policy forbids ip to. Turned
	// off, the module stays loaded until semodule -r hl-netns.
	selinux: *false | bool
}
