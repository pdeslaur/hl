// Package schema defines what hl understands: hosts, the platforms they run
// on, and the values modules share. Each module defines its own options next
// to its Go code under modules/.
package schema

// #Platform is what the agent needs to know about a host.
#Platform: {
	arch:     "arm" | "arm64" | "amd64" // GOARCH of the agent; arm is armv7
	stateDir: =~"^/"                    // agent binary, lock and manifest
	init:     "initd" | "systemd"
	// Run the agent through sudo, for hosts reached as a regular user.
	sudo: *false | bool
	// Installs the packages modules need: apt-get, or transactional-update into
	// the snapshot booted next. Absent on a host without a package manager.
	packages?: "apt" | "transactional"
	// The security module the host enforces, which modules adapt to: Debian
	// and Ubuntu confine with AppArmor, openSUSE with SELinux.
	lsm: "apparmor" | "selinux" | "none"
	// What configures the host's network, which the VLANs services need are
	// written for. Absent on a host whose network hl leaves alone.
	netconfig?: "netplan" | "networkmanager"
}

// #JetKVM keeps the agent in /userdata: firmware updates replace the rest.
#JetKVM: #Platform & {arch: "arm", stateDir: "/userdata/hl", init: "initd", lsm: "none"}

// #Debian is Debian, or a distribution built on it such as Raspberry Pi OS,
// reached as a user with sudo. The host sets its arch and what configures its
// network: stock Debian's ifupdown isn't one hl writes for.
#Debian: #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "apt", lsm: "apparmor", netconfig: _}

// #Ubuntu is Ubuntu, its network configured with netplan. The host sets its
// arch.
#Ubuntu: #Debian & {netconfig: "netplan"}

// #MicroOS is openSUSE MicroOS, whose root is read-only: packages are
// installed into a new snapshot, there once the host reboots. The host sets
// its arch.
#MicroOS: #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "transactional", lsm: "selinux", netconfig: "networkmanager"}

#Host: {
	platform: #Platform
	ssh: {
		// With a bastion, the address the bastion reaches, such as a private IP.
		host: string
		// Defaults to User in ~/.ssh/config, then the local user.
		user?: string
		// Reaches the host's SSH through a provider's managed access service,
		// for a host with no public SSH.
		bastion?: #Bastion
	}
	// The interface carrying its services' networks: untagged ones directly,
	// VLANs as <link>.<vlan>. Raspberry Pi OS names it eth0; distributions
	// keeping systemd's predictable names, end0 on a Pi.
	link: *"eth0" | string

	// Untagged macvlan networks of the lab the host has a shim on: a
	// bridge-mode macvlan on the link, through which the host reaches its own
	// services on that network, which the link itself can't. It takes its own
	// addresses, by DHCP and SLAAC, without a default route, and the dhclient
	// script of each service on the network routes the service's addresses
	// through it. The link's netplan id must be its name: the shim attaches
	// through a drop-in for netplan's file.
	shims: *[] | [...string]

	// Tagged macvlan networks of the lab the host has a VLAN interface for
	// beyond those its services are on, such as one a service moves to. Each
	// service asks for its own network's, and the platform's netconfig adds
	// them, with netplan or NetworkManager.
	vlans: *[] | [...string]

	// The host's own options for the NAS shares its services use: mount
	// options replacing the lab's, for shares without their own, and a
	// directory of a read-only root, such as MicroOS's /mnt, to mount a
	// tmpfs on first so systemd can create the mount points under it.
	nas?: {
		options?: string
		tmpfs?:   =~"^(/[a-z0-9_]+)+$"
	}

	// How the host's SPIRE agent attests, for a host whose services or host
	// modules use a SPIFFE ID (#SPIRE).
	identity?: #HostIdentity

	// Module instances, by name. The instance's `module` field names the Go
	// module that renders it.
	modules: [string]: #Module
}

#Module: {
	module: string
	// What the module publishes to the rest of the lab.
	#exports?: #Exports
	...
}

// #Bastion is a provider's managed access service. `provider` names the Go
// provider in hl/bastions that opens the way through it; the rest are its
// options, defined beside it.
#Bastion: {
	provider: string
	...
}

// #Secret is a secret hl resolves when it runs, from one of its providers: a
// 1Password reference, op://vault/item/field or
// op://vault/item/section/field, or an environment variable of hl's, for
// a lab keeping its secrets elsewhere. Each kind excludes the other's field
// itself: a field of hl.#Lab, which a spec embeds, doesn't close it.
#Secret: {op: =~"^op://[^/]+/[^/]+/.+", env?: _|_} | {env: =~"^[A-Za-z_][A-Za-z0-9_]*$", op?: _|_}

// #Artifact is a file downloaded when hl runs and checked against sha256.
#Artifact: {
	url:    string
	sha256: =~"^[0-9a-f]{64}$"
	// Path of the file inside a .tar.gz.
	extract?: string
}

// #WireGuardKey is a WireGuard public key: 32 bytes in base64.
#WireGuardKey: =~"^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$"
