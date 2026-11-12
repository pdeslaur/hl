package spire

import "github.com/pdeslaur/home-infra/hl/schema"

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
