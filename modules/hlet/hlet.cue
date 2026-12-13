package hlet

// #Lab is the lab's hlet: a dashboard with a card for each service, and on
// each host with services an unprivileged agent acting for it. hl fills in
// the service dashboard names with spec.json, #Spec: what should run, which
// the dashboard shows whether it runs or not. The service sets the rest:
// its host, uid, network, https and containers. Needs the lab's identity.
#Lab: {
	dashboard: =~"^[a-z0-9-]+$"
	// Hosts whose services the dashboard shows without acting on them, such
	// as the identity host: their services' actions are [].
	readOnly: *[] | [...string]
}

// #Action is what the dashboard may do to a service, through hlet: restart
// or stop its pod, as hl restart and hl stop do.
#Action: "restart" | "stop"

// #Extension extends a service with its hlet field.
#Extension: {
	// What the dashboard may do to the service, restart alone by default.
	// The lab's hlet sets it to [] on its readOnly hosts, and refuses stop
	// for the dashboard itself.
	hlet?: actions: *["restart"] | [...#Action]
}

// #Spec is the dashboard's spec.json: each host, and each service as the
// spec writes it.
#Spec: {
	hosts: [string]: readOnly: bool
	services: [string]: {
		host:     string
		uid:      int
		network?: string
		// The service's https.domains.
		domains?: [...string]
		// Every container of its pod, by name, as podman names it: its own,
		// <service>-<key>, and the sidecars hl adds, its facets' and the key
		// broker's fetch.
		containers: [string]: {
			image:      string
			autoUpdate: string
			health:     bool
			oneshot:    bool
			sidecar:    bool
		}
		// The services it calls over mTLS, and those calling it, by name: a
		// host's unit as <host>/<unit>.
		mtls?: {
			calls: [...string]
			callers: [...string]
		}
		actions: [...#Action]
		// Absent for a service without backups; offsite when restic copies
		// it offsite.
		backup?: offsite: bool
	}
}
