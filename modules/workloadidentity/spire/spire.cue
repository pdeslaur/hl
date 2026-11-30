package spire

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"list"
	"strings"

	"github.com/pdeslaur/hl/schema"
)

// #Identity gives a service its SPIFFE ID through its host's SPIRE agent,
// which issues its SVIDs from the registration entry #Entries renders. A
// service's workloadidentity.spire.
#Identity: {}

// #Entries renders the registration entries of the services that set
// workloadidentity, as the reconciler (ghcr.io/pdeslaur/spire-entries) in
// the server's pod reads them. Each entry is parented on the agent of the
// host the service runs on, so only that host's agent can obtain it, and
// selects the processes of the service's user: rootless podman puts them all
// under its user@<uid>.service, with the service's
// workloadidentity.dnsNames, if any, as its X.509-SVIDs' DNS SANs. A service
// copying its backups offsite also gets spiffe://<trust
// domain>/backup/<name>, selecting its offsite unit: a system unit, so the
// service's own processes can't obtain it. Sorted by service, so a move
// changes only its entries.
//
// A host's agent may hold one of several IDs, as while it moves to another
// node attestor: each entry is then repeated for each ID. The first keeps the
// entry's ID, the others get -1, -2...: once a host has one again, its
// entries keep their IDs and the reconciler only changes their parents.
#Entries: {
	trustDomain: string
	// A host's workloads are units of its own with SVIDs of their own, by
	// name: spiffe://<trust domain>/host/<host>/<name>, selecting the unit.
	hosts: [string]: workloads: [string]: string
	// Where services run, and their uids.
	services: [string]: {host: string, uid: int, workloadidentity?: {dnsNames?: [...string], spire?: {}}, offsite?: {}}
	// The IDs each host's agent may hold.
	agents: [string]: [string, ...string]

	// The prefix of the entry IDs the reconciler owns.
	prefix: "hl-"
	// A value, not a condition: a comprehension filtering services by host
	// silently skips those caught in a reference cycle, as spire-server is
	// when its own files hold these entries.
	_placement: {for s, v in services {(s): v.host}}
	entries: list.Concat([_services, _hosts])
	_services: list.FlattenN([for s in list.SortStrings([for s, _ in _placement {s}]) {[
		for i, parent in agents[_placement[s]] if services[s].workloadidentity != _|_ {
			if i == 0 {id: "\(prefix)svc-\(s)"}
			if i > 0 {id: "\(prefix)svc-\(s)-\(i)"}
			spiffeID: "spiffe://\(trustDomain)/svc/\(s)"
			parentID: parent
			selectors: ["systemd:id:user@\(services[s].uid).service"]
			if services[s].workloadidentity.dnsNames != _|_ {dnsNames: services[s].workloadidentity.dnsNames}
		},
		for i, parent in agents[_placement[s]] if services[s].offsite != _|_ {
			if i == 0 {id: "\(prefix)backup-\(s)"}
			if i > 0 {id: "\(prefix)backup-\(s)-\(i)"}
			spiffeID: "spiffe://\(trustDomain)/backup/\(s)"
			parentID: parent
			selectors: ["systemd:id:\(s)-offsite.service"]
		},
	]}], 1)
	_hosts: list.FlattenN([for h in list.SortStrings([for h, _ in hosts {h}]) for n in list.SortStrings([for n, _ in hosts[h].workloads {n}]) {[
		for i, parent in agents[h] {
			if i == 0 {id: "\(prefix)host-\(h)-\(n)"}
			if i > 0 {id: "\(prefix)host-\(h)-\(n)-\(i)"}
			spiffeID: "spiffe://\(trustDomain)/host/\(h)/\(n)"
			parentID: parent
			selectors: ["systemd:id:\(hosts[h].workloads[n])"]
		},
	]}], 1)
}

// #DevIDAgentID is the ID of an agent attesting with tpm_devid: it ends with
// the hex SHA-1 of the DevID certificate's DER.
#DevIDAgentID: {
	trustDomain: string
	// The DevID certificate, in PEM.
	certificate: string
	_body: strings.Join([for l in strings.Split(strings.TrimSpace(certificate), "\n") if !strings.HasPrefix(l, "-----") {l}], "")
	id: "spiffe://\(trustDomain)/spire/agent/tpm_devid/\(hex.Encode(sha1.Sum(base64.Decode(null, _body))))"
}

// #Agent runs the SPIRE agent as a hardened systemd service with its own
// user. It attests the host with tpm_devid, and serves the Workload API to
// every service at /run/spire/agent/public/api.sock, attesting workloads by
// their systemd unit and unix user.
#Agent: {
	module: "workloadidentity.spire.agent"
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
	// The host's identity: a DevID made in its TPM by `hl host devid`, its
	// certificate listed in the server's DevID bundle, and the key's blobs,
	// which only that TPM can load.
	tpmDevID: {
		certificate: string
		public:      bytes
		private:     bytes
	}
	// How long SVIDs must outlast an outage of the server; at least 24h.
	availabilityTarget: *"24h" | =~"^[0-9]+h$"
}
