package spire

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"list"
	"strings"
)

// #Identity gives a service its SPIFFE ID through its host's SPIRE agent,
// which issues its SVIDs from the registration entry #Entries renders. A
// service's workloadidentity.spire.
#Identity: {
	// The lab's identity plane, which hl.#Lab sets: its trust domain is the
	// service's SPIFFE ID's, and its server's pod runs the key broker deriving
	// the service's secrets.
	identity?: #SPIRE
}

// #Entries renders the registration entries of the services that set
// workloadidentity, as the reconciler (ghcr.io/pdeslaur/spire-entries) in
// the server's pod reads them. Each entry is parented on the agent of the
// host the service runs on, so only that host's agent can obtain it, and
// selects the processes of the service's user: rootless podman puts them all
// under its user@<uid>.service, with the service's
// workloadidentity.dnsNames, if any, as its X.509-SVIDs' DNS SANs. A
// service's units its facets export (schema.#Exports.spiffe.units), such as
// restic's offsite copy, each get an ID of their own, #UnitID, selecting
// the unit: a system unit, so the service's own processes can't obtain it.
// Sorted by service, so a move changes only its entries.
//
// The delegated identities hosts' modules and workloads export
// (schema.#Exports.spiffe.delegated) have no unit of their own, so their
// entries select hl-agents:<path>:<name>, a type no SPIRE attestor produces:
// no process gets the ID from the Workload API, only a delegate from the
// DelegatedIdentity API. One on several hosts has an entry for each, all with
// the same ID.
//
// The identities they export for a unit (schema.#Exports.spiffe.identities)
// have IDs of the same form, but select the unit, so its processes get them
// from the Workload API. Several may select one unit.
//
// A host's agent may hold one of several IDs, as while it moves to another
// node attestor: each entry is then repeated for each ID. The first keeps the
// entry's ID, the others get -1, -2...: once a host has one again, its
// entries keep their IDs and the reconciler only changes their parents. The
// entry of a delegated or a unit's identity always has the index, before the
// names: after them, it could be part of a name.
#Entries: {
	trustDomain: string
	// A host's workloads are units of its own with SVIDs of their own, by
	// name: spiffe://<trust domain>/host/<host>/<name>, selecting the unit.
	hosts: [string]: workloads: [string]: string
	// A host's delegated identities, by path and name:
	// spiffe://<trust domain>/<path>/<name>.
	hosts: [string]: delegated: [string]: [string]: {}
	// A host's identities for units, by path and name, each the unit it
	// selects: spiffe://<trust domain>/<path>/<name>.
	hosts: [string]: identities: [string]: [string]: string
	// Where services run, their uids, and the units their facets export.
	services: [string]: {
		host: string
		uid:  int
		workloadidentity?: {dnsNames?: [...string], spire?: {}}
		units?: [string]: {path: string, unit: string}
	}
	// The IDs each host's agent may hold, by host: none for a host without
	// an agent, whose services hl check refuses SPIFFE IDs.
	agents: [string]: [...string]

	// The prefix of the entry IDs the reconciler owns.
	prefix: "hl-"
	// A value, not a condition: a comprehension filtering services by host
	// silently skips those caught in a reference cycle, as spire-server is
	// when its own files hold these entries.
	_placement: {for s, v in services {(s): v.host}}
	entries: list.Concat([_services, _hosts, _delegated, _identities])
	_services: list.FlattenN([for s in list.SortStrings([for s, _ in _placement {s}]) {[
		for i, parent in agents[_placement[s]] if services[s].workloadidentity != _|_ {
			if i == 0 {id: "\(prefix)svc-\(s)"}
			if i > 0 {id: "\(prefix)svc-\(s)-\(i)"}
			spiffeID: (#ServiceID & {"trustDomain": trustDomain, service: s}).id
			parentID: parent
			selectors: ["systemd:id:user@\(services[s].uid).service"]
			if services[s].workloadidentity.dnsNames != _|_ {dnsNames: services[s].workloadidentity.dnsNames}
		},
		if services[s].units != _|_ for n in list.SortStrings([for n, _ in services[s].units {n}]) for i, parent in agents[_placement[s]] {
			let u = services[s].units[n]
			if i == 0 {id: "\(prefix)\(u.path)-\(s)"}
			if i > 0 {id: "\(prefix)\(u.path)-\(s)-\(i)"}
			spiffeID: (#UnitID & {"trustDomain": trustDomain, path: u.path, service: s}).id
			parentID: parent
			selectors: ["systemd:id:\(s)-\(u.unit)"]
		},
	]}], 1)
	_hosts: list.FlattenN([for h in list.SortStrings([for h, _ in hosts {h}]) for n in list.SortStrings([for n, _ in hosts[h].workloads {n}]) {[
		for i, parent in agents[h] {
			if i == 0 {id: "\(prefix)host-\(h)-\(n)"}
			if i > 0 {id: "\(prefix)host-\(h)-\(n)-\(i)"}
			spiffeID: (#HostID & {"trustDomain": trustDomain, host: h, workload: n}).id
			parentID: parent
			selectors: ["systemd:id:\(hosts[h].workloads[n])"]
		},
	]}], 1)
	_delegated: list.FlattenN([for h in list.SortStrings([for h, _ in hosts {h}]) for p in list.SortStrings([for p, _ in hosts[h].delegated {p}]) for n in list.SortStrings([for n, _ in hosts[h].delegated[p] {n}]) {[
		for i, parent in agents[h] {
			// A path has no "_", but both names may contain "-" and "_": the
			// length of the host's tells where it ends, so no two entries share
			// an ID. The server refuses other characters and longer IDs.
			id:       "\(prefix)\(p)_\(i)_\(len(h))_\(h)_\(n)" & =~"^[A-Za-z0-9._-]{1,255}$"
			spiffeID: (#DelegatedID & {"trustDomain": trustDomain, path: p, name: n}).id
			parentID: parent
			selectors: ["hl-agents:\(p):\(n)"]
		},
	]}], 1)
	_identities: list.FlattenN([for h in list.SortStrings([for h, _ in hosts {h}]) for p in list.SortStrings([for p, _ in hosts[h].identities {p}]) for n in list.SortStrings([for n, _ in hosts[h].identities[p] {n}]) {[
		for i, parent in agents[h] {
			// As a delegated identity's, with "unit" before the index: one of
			// the same host, path and name has another ID.
			id:       "\(prefix)\(p)_unit_\(i)_\(len(h))_\(h)_\(n)" & =~"^[A-Za-z0-9._-]{1,255}$"
			spiffeID: (#DelegatedID & {"trustDomain": trustDomain, path: p, name: n}).id
			parentID: parent
			selectors: ["systemd:id:\(hosts[h].identities[p][n])"]
		},
	]}], 1)
}

// #ServiceID is a service's SPIFFE ID, which its workloadidentity gives it:
// Lab.ServiceID in Go.
#ServiceID: {
	trustDomain: string
	service:     string
	id:          "spiffe://\(trustDomain)/svc/\(service)"
}

// #HostID is the SPIFFE ID of a host's workload, a unit of the host's own a
// host module exports: Lab.HostID in Go.
#HostID: {
	trustDomain: string
	host:        string
	workload:    string
	id:          "spiffe://\(trustDomain)/host/\(host)/\(workload)"
}

// #UnitID is the SPIFFE ID of a service's unit a facet exports, under a
// path of the facet's own, such as restic's offsite copy's /backup/<name>.
#UnitID: {
	trustDomain: string
	path:        string
	service:     string
	id:          "spiffe://\(trustDomain)/\(path)/\(service)"
}

// #DelegatedID is the SPIFFE ID of a delegated identity, or of an identity for
// a unit, that a host module or a workload exports, whichever host it's on. Its
// path is of the module's own, not one hl or SPIRE gives IDs under, and its
// name must be valid as a segment of a SPIFFE ID's path.
#DelegatedID: {
	trustDomain: string
	path:        =~"^[a-z0-9-]+$" & !="svc" & !="host" & !="spire"
	name:        =~"^[A-Za-z0-9._-]+$" & !="." & !=".."
	id:          "spiffe://\(trustDomain)/\(path)/\(name)"
}

// #AgentID is the ID of an agent attesting with a certificate, a DevID's
// with tpm_devid or a key on disk's with x509pop: it ends with the hex
// SHA-1 of the certificate's DER.
#AgentID: {
	trustDomain: string
	attest:      *"tpm_devid" | "x509pop"
	// The certificate, in PEM.
	certificate: string
	// What follows "-----BEGIN CERTIFICATE-----", in the first block alone. hl
	// refuses a certificate with more when it compiles the server, not here:
	// hl host devid, which replaces it, evaluates this first.
	let _parts = strings.Split(strings.Split(certificate, "-----END")[0], "-----")
	_body: strings.Join([for l in strings.Split(_parts[len(_parts)-1], "\n") if !strings.Contains(l, ":") {l}], "")
	id: "spiffe://\(trustDomain)/spire/agent/\(attest)/\(hex.Encode(sha1.Sum(base64.Decode(null, _body))))"
}
