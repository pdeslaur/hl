package hlet

import "github.com/pdeslaur/hl/schema"

// #Lab is the lab's hlet: a dashboard with a card for each service, and on
// each host with services hlet, an unprivileged agent the dashboard reads the
// host through, over mTLS on port, as the system user uid. hl fills in
// the service dashboard names with spec.json, #Spec: what should run, which
// the dashboard shows whether it runs or not. The service sets the rest:
// its host, uid, network, https and containers. Needs the lab's identity.
#Lab: {
	dashboard: =~"^[a-z0-9-]+$"
	// Hosts whose services the dashboard shows without acting on them, such
	// as the identity host: their services' actions are [].
	readOnly: *[] | [...string]
	// The port hlet listens on, on every address of its host: the firewall
	// lets the dashboard's address alone reach it.
	port: *9450 | int & >=1024 & <65536
	// hlet's user and group: static, as the system bus refuses dynamic users.
	// Below the services' uids.
	uid: *1991 | int & >=1000 & <2000
	// The dashboard's image, which hl runs as the service dashboard names:
	// that service sets https, whose port it serves on behind Caddy.
	image: *"ghcr.io/pdeslaur/hlet-dashboard:latest" | schema.#Image
	// The dashboard signs its users in itself, with the lab's sso issuer,
	// which has to be PocketID, instead of its service's https.auth. clientID
	// is its OIDC client there, whose callback URL is /auth/callback on the
	// service's domains. It authenticates with the dashboard's JWT-SVID, its
	// audience the issuer, through the client's federated identity.
	auth?: clientID: string & !=""
}

// #Action is what the dashboard may do to a service, through hlet: restart
// or stop its pod, as hl restart and hl stop do.
#Action: "restart" | "stop"

// #Extension extends a service with its hlet field.
#Extension: {
	// What the dashboard may do to the service, restart alone by default.
	// The lab's hlet sets it to [] on its readOnly hosts, and refuses stop
	// for the dashboard itself.
	hlet?: {
		actions: *["restart"] | [...#Action]
		// hlet on the service's host, as the lab's hlet sets it: the
		// dashboard's SPIFFE ID, the only client it serves, its port and its
		// uid.
		host?: {
			dashboard: =~"^spiffe://"
			port:      int
			uid:       int
		}
	}
}

// #Spec is the dashboard's spec.json: each host, and each service as the
// spec writes it.
#Spec: {
	// Each host: those services name run hlet, which the dashboard reaches at
	// address, on port, as spiffe://<trust domain>/host/<host>/hlet.
	hosts: [string]: {
		address:  string
		readOnly: bool
	}
	port: int
	// Who signs the dashboard's users in, when it does so itself.
	auth?: {
		issuer:   string
		clientID: string
	}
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
