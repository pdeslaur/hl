// Package hl defines a homelab as hl understands it. A spec embeds #Lab in
// one line:
//
//	package lab
//
//	import "github.com/pdeslaur/hl"
//
//	hl.#Lab
package hl

import (
	"list"

	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/schema"
)

// #Lab is a homelab: its hosts, the networks its services run on, and its
// services, each placed on a host, with hl's fleet-wide checks. Any other
// top-level field of a spec is hidden: hl rejects the rest.
#Lab: {
	hosts: [string]:    schema.#Host
	networks: [string]: schema.#Network
	// The NFS server whose shares services' volumes and backups may be on.
	nas?: schema.#NAS
	// SPIRE, giving services and hosts' units their SPIFFE IDs.
	identity?: schema.#SPIRE
	// The images of the containers hl adds to services' pods.
	sidecars: schema.#Sidecars
	// Services, named by their keys. Each runs on the host its host field names:
	// hl derives each host's services from it, never CUE, as a comprehension
	// over services whose condition is caught in a reference cycle, such as a
	// service looking up hosts, silently skips the service. A service takes the
	// lab's sidecar images, its network's declaration as net, and the lab's nas
	// and identity.
	services: [Name=string]: S=(#Service & {
		name:     Name
		sidecars: _sidecars
		if S.network != _|_ {net: _networks[S.network]}
		if _nas != _|_ {nas: _nas}
		if _identity != _|_ {identity: _identity}
	})
	let _sidecars = sidecars

	let _networks = networks

	let _nas = nas

	let _identity = identity

	// Fleet-wide invariants, as unification: a broken one is a conflict or a
	// reference to a missing field. They live in hidden fields, which hl
	// validates along with the rest of the spec.

	// Each service runs on a host of the lab.
	_placement: {for n, s in services {(n): hosts[s.host] & {}}}

	// Services run under systemd.
	_systemd: {for n, s in services {(n): hosts[s.host].platform.init & "systemd"}}

	// No two services on a host publish the same port.
	_ports: {for n, s in services if s.ports != _|_ for p in s.ports {"\(s.host):\(p)": n}}

	// uids are unique.
	_uids: {for n, s in services {"\(s.uid)": n}}

	// A service's volumes and repository on NAS shares name the lab's.
	_shares: {
		for n, s in services {
			for c, ct in s.containers for t, v in ct.volumes if v.nfs != _|_ {
				"\(n).\(c).\(t)": nas.shares[v.nfs.share] & {}
			}
			if s.backup.restic.repository.nfs != _|_ {
				"\(n).backup": nas.shares[s.backup.restic.repository.nfs.share] & {}
			}
		}
	}

	// How each host's agent attests, and the certificates it may attest with:
	// its own, then the one replacing it. On identity, not its fields: a
	// spec's devid may refer back to what depends on this, and a condition
	// caught in a cycle silently skips the host.
	_agents: {for h, v in hosts if v.identity != _|_ {
		(h): {
			attest: v.identity.attest
			certificates: [
				if v.identity.devid != _|_ {v.identity.devid.certificate},
				if v.identity.x509pop != _|_ {v.identity.x509pop.certificate},
				if v.identity.next != _|_ {v.identity.next.certificate},
			]
		}
	}}

	// The SPIRE server is one of the lab's services, which hl fills in with
	// the registration entries: hosts' units with SPIFFE IDs of their own,
	// and services'. Entries take only the fields they need: whole services
	// would include the server's, whose files hold them.
	if identity != _|_ {
		let entries = spire.#Entries & {
			trustDomain: identity.trustDomain
			"hosts": {for n, h in hosts {(n): workloads: {for _, m in h.modules if m.module == "logs.journal" {(m.name): m.unit}}}}
			agents: {for h, _ in hosts {(h): [if _agents[h] != _|_ for c in _agents[h].certificates {(spire.#AgentID & {trustDomain: identity.trustDomain, attest: _agents[h].attest, certificate: c}).id}]}}
			"services": {for n, s in services {(n): {
				host: s.host
				uid:  s.uid
				if s.workloadidentity != _|_ {workloadidentity: s.workloadidentity}

				// The server has one, which its own entries can't ask it for: the
				// condition above would be caught in a cycle.
				if n == identity.server.service {workloadidentity: {}}
				if s.backup.restic.offsite != _|_ {offsite: {}}
			}}}
		}
		services: (identity.server.service): (spire.#Server & {
			"identity": _identity
			"sidecars": _sidecars
			agents:     _agents
			"entries":  entries
		}).service
		// The bundle publisher's credentials, set here: from inside
		// #Server, CUE leaves the secrets' kinds unresolved.
		if identity.server.bundlePublisher != _|_ {
			services: (identity.server.service): secrets: {
				AWS_ACCESS_KEY_ID:     identity.server.bundlePublisher.s3.accessKeyID
				AWS_SECRET_ACCESS_KEY: identity.server.bundlePublisher.s3.secretAccessKey
			}
		}
	}

	// A host's shims are on the lab's untagged macvlan networks.
	_shims: {for h, v in hosts for n in v.shims {"\(h).\(n)": {
		macvlan: networks[n].macvlan & {}
		untagged: (networks[n].macvlan.vlan == _|_) & true
	}}}

	// A host's extra VLANs are the lab's tagged macvlan networks.
	_vlans: {for h, v in hosts for n in v.vlans {"\(h).\(n)": {
		macvlan: networks[n].macvlan & {}
		tagged: (networks[n].macvlan.vlan != _|_) & true
	}}}

	// Host and service names are disjoint, so a command's argument names one
	// or the other.
	_names: {
		for n, _ in hosts {(n): "host"}
		for n, _ in services {(n): "service"}
	}

	// Both ends declare each mTLS edge: the callee's mtls.callers and the
	// caller's mtls.calls. A caller that isn't a service is a host.
	_callers: {for n, s in services if s.mtls.callers != _|_ {
		(n): [for c, _ in s.mtls.callers {c}]
	}}
	_mtlsCallers: {for n, cs in _callers for c in cs if services[c] != _|_ {"\(c)->\(n)": services[c].mtls.calls[n]}}
	_mtlsHostCallers: {for n, cs in _callers for c in cs if services[c] == _|_ {"\(c)->\(n)": hosts[c]}}
	_mtlsCalls: {for n, s in services if s.mtls.calls != _|_ for c, _ in s.mtls.calls {"\(n)->\(c)": list.Contains(_callers[c], n) & true}}
}
