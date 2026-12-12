package schema

// #Network is a network services run on, declared by its kind. Each kind
// excludes the others' fields itself: in a spec embedding hl.#Lab, CUE
// doesn't close the disjuncts, and {macvlan: {}} would match the host's too.
#Network: {
	// A macvlan on the link of the host a service runs on: without a vlan,
	// on the link untagged; with one, on the VLAN interface <link>.<vlan>.
	// Each service on it gets a MAC of its own, derived from its uid, and its
	// address by DHCP.
	macvlan: {
		vlan?: int & >0 & <4095
		mtu?:  int & >=576 & <=9000
	}
	host?: _|_
} | {
	// The host's own network namespace, shared with the host and every
	// service on it, as a VPN client like Tailscale needs to reach the
	// host's routes and devices.
	host: {}
	macvlan?: _|_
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

// #Image is a fully qualified image reference, so auto-updates know the
// registry.
#Image: =~"^[a-z0-9.-]+\\.[a-z]+/"

// #Sidecars are the images of the containers hl adds to services' pods.
// hl.#Lab sets them for every service: point one at a fork or a mirror.
#Sidecars: {
	// Fetches a service's derived secrets, and derives them in the SPIRE
	// server's pod.
	keybroker: *"ghcr.io/pdeslaur/keybroker:latest" | #Image
	// Reconciles the SPIRE server's registration entries with the lab's.
	spireEntries: *"ghcr.io/pdeslaur/spire-entries:latest" | #Image
}
