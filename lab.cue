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
	"strconv"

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
	// Single sign-on, for every service's https.auth.
	sso?: schema.#SSO
	// The tunnels of forwarders and the services they forward ports to.
	wireguard?: schema.#WireGuard
	// The images of the containers hl adds to services' pods.
	sidecars: schema.#Sidecars
	// Services, named by their keys. Each runs on the host its host field names:
	// hl derives each host's services from it, never CUE, as a comprehension
	// over services whose condition is caught in a reference cycle, such as a
	// service looking up hosts, silently skips the service. A service takes the
	// lab's sidecar images, its network's declaration as net, and the lab's nas
	// and identity.
	//
	// Its https.auth signs users in with the lab's sso issuer, unless it
	// names its own, and authenticates its client with a SPIFFE ID only with
	// an issuer accepting it.
	//
	// Its mTLS callers get their SPIFFE IDs: a service's, or a host's unit's,
	// named by host: {name, unit}. Its calls are wired from the callee's side: the
	// client listens on the target the callee forwards it to, the caller's
	// own or the callee's, and dials the callee's listener for it, its own
	// port or the callee's, at the callee's dnsName, <callee>.<domain> by
	// default, on a macvlan network, or at its host's address otherwise,
	// accepting the callee's SPIFFE ID. Each can be set instead.
	services: [Name=string]: S=(#Service & {
		name:     Name
		sidecars: _sidecars
		if S.network != _|_ {net: _networks[S.network]}

		// SPIRE, giving the service its SPIFFE ID, is the lab's identity.
		if _identity != _|_ {workloadidentity?: spire?: identity: _identity}
		if _sso != _|_ {
			https?: auth?: issuer:   *_sso.issuer | _
			https?: bearer?: issuer: *_sso.issuer | _
			if _sso.kind != "pocketid" {https?: auth?: clientAssertion?: error("a JWT-SVID as the client's credential needs sso.kind: \"pocketid\"")}
			if _sso.kind != "pocketid" {https?: bearer?: error("checking access tokens needs sso.kind: \"pocketid\"")}
		}

		mtls?: callers?: [C=string]: X={
			if X.host == _|_ if _hosts[C] == _|_ {id: *(spire.#ServiceID & {trustDomain: _identity.trustDomain, service: C}).id | _}
			if X.host != _|_ {id: *(spire.#HostID & {trustDomain: _identity.trustDomain, host: X.host.name, workload: X.host.unit}).id | _}
		}
		mtls?: calls?: [Callee=string]: {
			let e = _mtlsEnds[Callee]
			let c = e.callers[Name]
			localPort: *[if c.target != _|_ {c.target}, if c.socket == _|_ {e.target}][0] | _
			address: *"\(e.at):\([if c.port != _|_ {c.port}, e.port][0])" | _
			spiffeID: *(spire.#ServiceID & {trustDomain: _identity.trustDomain, service: Callee}).id | _
		}
	})
	let _sidecars = sidecars

	let _networks = networks

	let _identity = identity

	let _sso = sso

	// The lab's tunnels, past services' edge.wireguard.
	let _wg = wireguard

	let _hosts = hosts

	// Each service's mTLS listeners, as the calls to it read them: only what
	// they need, so a call never evaluates its callee's own calls, which may
	// call back.
	_mtlsEnds: {for n, s in services {(n): {
		if s.mtls.port != _|_ {port: s.mtls.port}
		if s.mtls.target != _|_ {target: s.mtls.target}
		if identity != _|_ {
			at: [
				if s.net.macvlan != _|_ {[if s.mtls.dnsName != _|_ {s.mtls.dnsName}, "\(n).\(identity.domain)"][0]},
				hosts[s.host].ssh.host,
			][0]
		}
		callers: {if s.mtls.callers != _|_ for c, v in s.mtls.callers {(c): {
			if v.port != _|_ {port: v.port}
			if v.target != _|_ {target: v.target}
			if v.socket != _|_ {socket: true}
		}}}
	}}}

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

	// The NAS shares a service's volumes, and what its facets export, name
	// the lab's.
	_shares: {
		for n, s in services {
			for c, ct in s.containers for t, v in ct.volumes if v.nfs != _|_ {
				"\(n).\(c).\(t)": nas.shares[v.nfs.share] & {}
			}
		}

		// The shares services' facets export (schema.#Exports.nas.shares), by use.
		for n, es in _serviceExports for e in es for use, share in *e.nas.shares | {} {
			"\(n).\(use)": nas.shares[share] & {}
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
			"hosts": {for n, w in _hostWorkloads {(n): workloads: w}}
			agents: {for h, _ in hosts {(h): [if _agents[h] != _|_ for c in _agents[h].certificates {(spire.#AgentID & {trustDomain: identity.trustDomain, attest: _agents[h].attest, certificate: c}).id}]}}
			"services": {for n, s in services {(n): {
				host: s.host
				uid:  s.uid
				// Its DNS names only: the implementation holds the lab's identity.
				if s.workloadidentity != _|_ {workloadidentity: {if s.workloadidentity.dnsNames != _|_ {dnsNames: s.workloadidentity.dnsNames}}}

				// The server has one, which its own entries can't ask it for: the
				// condition above would be caught in a cycle.
				if n == identity.server.service {workloadidentity: {}}
				if len(_serviceUnits[n]) > 0 {units: _serviceUnits[n]}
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
	// caller's mtls.calls. A caller that isn't a service is a host, or a
	// host's unit, which that host's modules register.
	_callers: {for n, s in services if s.mtls.callers != _|_ {
		(n): [for c, _ in s.mtls.callers {c}]
	}}
	_mtlsCallers: {for n, cs in _callers for c in cs if services[c] != _|_ {"\(c)->\(n)": services[c].mtls.calls[n]}}
	_mtlsHostCallers: {for n, s in services if s.mtls.callers != _|_ for c, v in s.mtls.callers if services[c] == _|_ if v.host == _|_ {"\(c)->\(n)": hosts[c]}}
	// A host's unit calling is a workload of that host.
	_mtlsHostUnits: {for n, s in services if s.mtls.callers != _|_ for c, v in s.mtls.callers if v.host != _|_ {"\(c)->\(n)": _hostWorkloads[v.host.name][v.host.unit]}}

	// Each host's units with SPIFFE IDs of their own, by workload name: those
	// its modules export (schema.#Exports.spiffe.workloads). A default, not
	// a condition: these feed the entries, and a condition caught in a cycle
	// through them silently skips a host's modules, as it did the test lab's
	// pi01 and pi02.
	_hostWorkloads: {for n, h in hosts {(n): {for _, m in h.modules for k, u in *m.#exports.spiffe.workloads | {} {(k): u}}}}

	// Each service's units with SPIFFE IDs of their own, by name
	// (schema.#Exports.spiffe.units).
	_serviceUnits: {for n, es in _serviceExports {(n): {
		for e in es for k, u in *e.spiffe.units | {} {(k): u}
	}}}

	// What each service's facets and extensions, or their implementations,
	// export (schema.#Exports), found without naming any. Only their fields:
	// the SPIRE server's core fields hold its entries, which read these.
	_serviceExports: {for n, s in services {(n): [
		for f in #FacetFields if s[f] != _|_ {*s[f].#exports | {}},
		for f in #FacetFields if s[f] != _|_ for _, i in *(s[f] & {}) | {} {*i.#exports | {}},
	]}}

	// The tunnels of forwarders, hosts' modules exporting what they forward
	// (schema.#Exports.wireguard), and the services whose ports they forward:
	// each service's addresses from its uid, a forwarder's the prefixes'
	// first, and both ends' keys from wireguard.keys. A service forwarded by
	// two forwarders conflicts here.
	_forwarderOf: {for h, host in hosts for mn, m in host.modules for _, svc in *m.#exports.wireguard.forwards.tcp | {} {
		(svc): {host: h, module: mn}
	}}
	if wireguard != _|_ {
		_wgForwarder: {
			ipv4: "\(_wg.ipv4).0.1"
			ipv6: "\(_wg.ipv6)::1"
		}
		_wgPeer: {for n, s in services {(n): {
			ipv4: "\(_wg.ipv4).\(div(s.uid, 256)).\(mod(s.uid, 256))"
			ipv6: "\(_wg.ipv6)::\(strconv.FormatInt(s.uid, 16))"
		}}}
		for svc, f in _forwarderOf {
			let fw = hosts[f.host].modules[f.module]
			services: (svc): edge: {
				ports: [for port, s in fw.#exports.wireguard.forwards.tcp if s == svc {strconv.Atoi(port)}]
				wireguard: {
					address: _wgPeer[svc]
					peer: endpoint: "\(fw.endpoint):\(fw.listenPort)"
					if _wg.keys[f.host] != _|_ {peer: publicKey: _wg.keys[f.host]}
					if _wg.keys[svc] != _|_ {publicKey: *_wg.keys[svc] | _}
				}
			}
			hosts: (f.host): modules: (f.module): {
				address: _wgForwarder
				if _wg.keys[f.host] != _|_ {publicKey: *_wg.keys[f.host] | _}
				peers: (svc): {
					_wgPeer[svc]
					if _wg.keys[svc] != _|_ {publicKey: _wg.keys[svc]}
				}
			}
		}
	}
	_mtlsCalls: {for n, s in services if s.mtls.calls != _|_ for c, _ in s.mtls.calls {"\(n)->\(c)": list.Contains(_callers[c], n) & true}}
}
