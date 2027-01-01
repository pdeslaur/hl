package schema

// #Exports is what a module publishes to the rest of the lab, in its CUE
// definition's #exports, which hl.#Lab collects without naming the module:
// a module from another Go module publishes the same way as hl's own. A
// definition, it is never among the module's options, which Go decodes.
#Exports: {
	// SPIFFE IDs of the module's own, which spire.#Entries registers. A
	// module exporting any also asks for the host's SPIRE agent
	// (modules.Needs.SPIFFE).
	spiffe?: {
		// A host module's workloads by name, each the unit it selects:
		// spiffe://<trust domain>/host/<host>/<name>.
		workloads?: [string]: string
		// A service facet's units of the service's own by name, each
		// spiffe://<trust domain>/<path>/<service>, selecting the system unit
		// <service>-<unit>.
		units?: [string]: {
			path: =~"^[a-z0-9-]+$"
			unit: =~"^[a-z0-9-]+\\.service$"
		}
		// A host module's or a workload's delegated identities, by path and
		// name, for what SPIRE can't tell apart by unit:
		// spiffe://<trust domain>/<path>/<name>, the same on every host
		// exporting it. No process can obtain one by itself, only a delegate
		// on SPIRE's DelegatedIdentity API: the selector,
		// hl-agents:<path>:<name>, is of no SPIRE attestor
		// (spire.#DelegatedID checks the path and the name).
		delegated?: [string]: [string]: {}
		// A host module's or a workload's identities for units it chooses, by
		// path and name, each the unit that may get it:
		// spiffe://<trust domain>/<path>/<name>, the same on every host
		// exporting it. One unit may have several: any process in it can get
		// them all from the Workload API, and must choose the one it wants
		// (spire.#DelegatedID checks the path and the name).
		identities?: [string]: [string]: string
	}
	// The lab's NAS shares a facet uses beyond the service's volumes, each by
	// its use, such as restic's repository, which hl.#Lab checks the lab's
	// nas declares.
	nas?: shares?: [string]: string
	// A host module forwarding ports to services over the lab's WireGuard
	// tunnels (hl.#Lab's wireguard): each TCP port to a service, by name.
	// hl.#Lab reads its endpoint and listenPort for the services' peer, and
	// sets its address, its peers and, once the host reports it, its
	// publicKey, so it has those options.
	wireguard?: forwards?: tcp?: [=~"^[0-9]+$"]: string
	// The containers a service facet adds to the service's pod, each
	// <service>-<name>, which the lab's dashboard lists beside the service's
	// own (hlet.#Spec). A test keeps them in step with the pod the facet
	// renders.
	containers?: [=~"^[a-z0-9-]+$"]: {
		image:      string
		autoUpdate: "registry" | "local" | "off"
	}
}
