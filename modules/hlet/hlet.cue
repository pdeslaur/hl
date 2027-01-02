package hlet

import (
	"struct"

	"github.com/pdeslaur/hl/schema"
)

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
	// Who may restart and stop services from the dashboard, by the claims of
	// their ID token, e.g. groups: "admins". Each claim named here must be that
	// value, or a list with it. Name only claims that users can't set for
	// themselves. Also needs the dashboard's https.auth: without both, hlet
	// refuses every action, and the dashboard is view-only. Caddy then passes
	// the dashboard its users' ID tokens, which needs caddy-pocketid 0.6.0.
	adminClaims?: struct.MinFields(1) & {[=~"^[^\\p{Cc}]+$"]: =~"^[^\\p{Cc}]+$"}
	// The port hlet listens on, on every address of its host: the firewall
	// lets the dashboard's address alone reach it.
	port: *9450 | int & >=1024 & <65536
	// hlet's user and group: static, as the system bus refuses dynamic users.
	// Below the services' uids.
	uid: *1991 | int & >=1000 & <2000
	// The dashboard's image, which hl runs as the service dashboard names:
	// that service sets https, whose port it serves on behind Caddy.
	image: *"ghcr.io/pdeslaur/hlet-dashboard:latest" | schema.#Image
}

// #Action is what the dashboard may do to a service, through hlet: restart
// or stop its pod, as hl restart and hl stop do. restart also allows restarting
// each of its long-running containers alone, sidecars included.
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
		// uid, and whose requests to act on services it accepts: those of the
		// users with every one of claims, signed in by issuer as the
		// dashboard's clientID.
		host?: {
			dashboard: =~"^spiffe://"
			port:      int
			uid:       int
			admins?: {
				issuer:   string
				clientID: string
				claims: [string]: string
			}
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
	// The lab's hlet.adminClaims: the dashboard shows the other users as
	// view-only. hlet has its own copy, and decides.
	adminClaims?: [string]: string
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
