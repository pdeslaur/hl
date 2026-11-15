package spire

import (
	"list"

	"github.com/pdeslaur/home-infra/hl/schema"
)

// #Entries renders the registration entries of the services that set spiffe,
// as the reconciler (ghcr.io/pdeslaur/spire-entries) in the server's pod
// reads them. Each entry is parented on the agent of the host the service runs
// on, so only that host's agent can obtain it, and selects the processes of
// the service's user: rootless podman puts them all under its
// user@<uid>.service. A service copying its backups offsite also gets
// spiffe://<trust domain>/backup/<name>, selecting its offsite unit: a system
// unit, so the service's own processes can't obtain it. Sorted by service, so
// a move changes only its entries.
#Entries: {
	trustDomain: string
	// Where services run, and their uids.
	hosts: [string]: services: [...string]
	services: [string]: {uid: int, spiffe?: {}, offsite?: {}}

	// The prefix of the entry IDs the reconciler owns.
	prefix: "hl-"
	_placement: {for h, host in hosts for s in host.services {(s): h}}
	entries: list.FlattenN([for s in list.SortStrings([for s, _ in _placement {s}]) {[
		if services[s].spiffe != _|_ {
			id:       "\(prefix)svc-\(s)"
			spiffeID: "spiffe://\(trustDomain)/svc/\(s)"
			parentID: "spiffe://\(trustDomain)/spire/agent/x509pop/\(_placement[s])"
			selectors: ["systemd:id:user@\(services[s].uid).service"]
		},
		if services[s].offsite != _|_ {
			id:       "\(prefix)backup-\(s)"
			spiffeID: "spiffe://\(trustDomain)/backup/\(s)"
			parentID: "spiffe://\(trustDomain)/spire/agent/x509pop/\(_placement[s])"
			selectors: ["systemd:id:\(s)-offsite.service"]
		},
	]}], 1)
}

// #Agent runs the SPIRE agent as a hardened systemd service with its own
// user. It attests the host with x509pop, and serves the Workload API to every
// service at /run/spire/agent/public/api.sock, attesting workloads by their
// systemd unit and unix user.
#Agent: {
	module: "spire.agent"
	// The agent's user and group: static, since the system bus refuses
	// dynamic users, and the systemd attestor needs it. Below the services' uids.
	uid: *1990 | int & >=1000 & <2000
	// The SPIRE release for the host's architecture, extracting spire-agent.
	release:     schema.#Artifact
	trustDomain: string
	server: {
		address: string
		port:    *8081 | int & >0 & <65536
	}
	// The server's bundle in the spiffe format, fetched only when the agent
	// has none saved: on first start, or after losing its data directory.
	trustBundleURL: =~"^https://"
	// The host's identity: a self-signed certificate whose common name is the
	// host's name, listed in the server's agents.pem, and its private key.
	x509pop: {
		certificate: string
		key:         schema.#Secret
	}
	// How long SVIDs must outlast an outage of the server; at least 24h.
	availabilityTarget: *"24h" | =~"^[0-9]+h$"
}
