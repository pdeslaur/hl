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
	"encoding/json"
	"list"
	"strings"

	wg "github.com/pdeslaur/hl/modules/edge/wireguard"
	hletpkg "github.com/pdeslaur/hl/modules/hlet"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/schema"
)

// #Lab is a homelab: its hosts, the networks its services run on, and its
// services, each placed on a host, with hl's fleet-wide checks. Any other
// top-level field of a spec is hidden: hl rejects the rest.
#Lab: {
	// Third-party service extensions may be embedded into every service by
	// unifying #Extensions in a spec, as
	// github.com/pdeslaur/hl-sample-module shows:
	// hl.#Lab & {#Extensions: sample.#Extensions, #ExtraFacetFields: sample.#FacetFields}.
	#Extensions: {}

	// Extra facet field names added by #Extensions that emit schema.#Exports.
	#ExtraFacetFields: *[] | [...string]

	mtls.#LabWiring
	wg.#LabWiring

	hosts: [string]: schema.#Host & {
		// How the host's SPIRE agent attests, for a host whose services or host
		// modules use a SPIFFE ID (spire.#SPIRE).
		identity?: spire.#HostIdentity
	}
	networks: [string]: schema.#Network
	// The NFS server whose shares services' volumes and backups may be on.
	nas?: nfs.#NAS
	// SPIRE, giving services and hosts' units their SPIFFE IDs.
	identity?: spire.#SPIRE
	// Single sign-on, for every service's https.auth.
	sso?: https.#SSO
	// The tunnels of forwarders and the services they forward ports to.
	wireguard?: wg.#Lab
	// The dashboard, with a card for each service.
	hlet?: hletpkg.#Lab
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
	#ServiceDef: {
		#Service
		#Extensions
	}
	services: [Name=string]: S=(#ServiceDef & {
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

		// What the dashboard may do to it: nothing on a read-only host, and
		// never stopping the dashboard itself.
		if _hlet != _|_ {
			hlet: {}
			if _identity != _|_ {hlet: host: {
				dashboard: (spire.#ServiceID & {trustDomain: _identity.trustDomain, service: _hlet.dashboard}).id
				port: _hlet.port
				uid:  _hlet.uid
				if _hletAdmins.admins != _|_ {admins: _hletAdmins.admins}
			}}
			if list.Contains(_hlet.readOnly, S.host) {hlet: actions: []}
			if Name == _hlet.dashboard {
				hlet: actions: [...!="stop"]
				// With Caddy's sign-in, the dashboard shows who is signed in, and
				// a button signing them out.
				https?: auth?: {
					forwardClaims: preferred_username: *"X-Remote-User" | _
					logoutPath: *"/logout" | _

					// Once the lab names its admins, the dashboard gets the user's
					// ID token, with their groups when the admins are one: hlet
					// checks it before acting on a service.
					if _hlet.adminClaims != _|_ {
						if _hlet.adminClaims.groups != _|_ {scopes: *["groups"] | _}
						forwardIDToken: *"X-Id-Token" | _
					}
				}
			}
		}
		if _hlet == _|_ {hlet?: error("hlet.actions needs the lab's hlet")}
	})
	let _sidecars = sidecars

	let _hlet = hlet

	// Whose requests to act on services hlet accepts: the users with
	// the admins' claims, signed in to the dashboard by Caddy.
	_hletAdmins: {
		if hlet.adminClaims != _|_ if services[hlet.dashboard].https.auth != _|_ {
			admins: {
				issuer:   services[hlet.dashboard].https.auth.issuer
				clientID: services[hlet.dashboard].https.auth.clientID
				claims:   hlet.adminClaims
			}
		}
	}

	let _networks = networks

	let _identity = identity

	let _sso = sso

	// Workloads, named by their keys: independently scoped modules placed on a
	// host outside the Podman service model.
	workloads: [Name=string]: schema.#Workload & {
		name: Name
	}

	// Fleet-wide invariants, as unification: a broken one is a conflict or a
	// reference to a missing field. They live in hidden fields, which hl
	// validates along with the rest of the spec.

	// Each service and workload runs on a host of the lab.
	_placement: {
		for n, s in services {(n): hosts[s.host] & {}}
		for n, w in workloads {(n): hosts[w.host] & {}}
	}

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
	// delegated identities, identities for units, and services'. Entries take
	// only the fields they need: whole services would include the server's,
	// whose files hold them.
	if identity != _|_ {
		let entries = spire.#Entries & {
			trustDomain: identity.trustDomain
			"hosts": {for n, w in _hostWorkloads {(n): workloads: w}}
			"hosts": {for n, d in _hostDelegated {(n): delegated: {for p, ks in d for k, _ in ks if (spire.#DelegatedID & {trustDomain: "", path: p, name: k}).id != _|_ {(p): (k): {}}}}}
			"hosts": {for n, d in _hostIdentities {(n): identities: {for p, ks in d for k, us in ks if (spire.#DelegatedID & {trustDomain: "", path: p, name: k}).id != _|_ {(p): (k): [for u, _ in us {u}][0]}}}}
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

	// hlet acts with SVIDs, so it needs the lab's identity. A hidden field, not
	// hlet: a condition on what it sets is caught in a cycle and skipped.
	_hletIdentity: {if hlet != _|_ if identity == _|_ {identity: error("hlet needs the lab's identity")}}

	// The dashboard is one of the lab's services, which hl fills in with
	// spec.json: every host, and every service as written.
	if hlet != _|_ {
		_hletReadOnly: {for h in hlet.readOnly {(h): hosts[h] & {}}}

		let spec = hletpkg.#Spec & {
			"hosts": {for h, v in hosts {(h): {
				address:  v.ssh.host
				readOnly: list.Contains(hlet.readOnly, h)
			}}}
			port: hlet.port
			if hlet.adminClaims != _|_ {adminClaims: hlet.adminClaims}
			"services": {for n, s in services {(n): {
				host: s.host
				uid:  s.uid
				if s.network != _|_ {network: s.network}
				if s.https != _|_ {domains: s.https.domains}

				// Its own containers, those its facets add, and the key broker's
				// fetch, when a container lists a derived secret.
				let fetch = [for _, ct in s.containers for line in ct.secrets
					let secret = s.secrets[strings.Split(line, ",")[0]]
					if secret.derive != _|_ || len([for p in *secret.parts | [] if p.derive != _|_ {p}]) > 0 {line}]
				containers: {
					for c, ct in s.containers {"\(n)-\(c)": {
						image:      ct.image
						autoUpdate: ct.autoUpdate
						health:     ct.health != _|_
						oneshot:    ct.oneshot
						sidecar:    false
					}}
					for e in _serviceExports[n] for c, ct in *e.containers | {} {"\(n)-\(c)": {
						image:      ct.image
						autoUpdate: ct.autoUpdate
						health:     false
						oneshot:    false
						sidecar:    true
					}}
					if len(fetch) > 0 {"\(n)-secrets": {
						image:      s.sidecars.keybroker
						autoUpdate: "off"
						health:     false
						oneshot:    true
						sidecar:    true
					}}
				}
				if s.mtls != _|_ {
					let callers = *s.mtls.callers | {}
					mtls: {
						calls: list.SortStrings([for k, _ in *s.mtls.calls | {} {k}])
						"callers": list.SortStrings(list.Concat([
							[for k, c in callers if c.host == _|_ {k}],
							[for _, c in callers if c.host != _|_ {"\(c.host.name)/\(c.host.unit)"}],
						]))
					}
				}
				actions: s.hlet.actions
				if (s.backup & {}) != _|_ {backup: offsite: s.backup.restic.offsite != _|_}
			}}}
		}
		services: (hlet.dashboard): {
			files: "spec.json": json.Indent(json.Marshal(spec), "", "  ") + "\n"
			// Its SVID, from the Workload API, is what hlet accepts.
			workloadidentity: {}
			containers: app: {
				image:       hlet.image
				workloadAPI: true
				volumes: "/etc/dashboard/spec.json": "~/.config/spec.json:ro"
				// Caddy, signing users in, proxies to it on https.port.
				if services[hlet.dashboard].https != _|_ {
					env: DASHBOARD_LISTEN: "127.0.0.1:\(services[hlet.dashboard].https.port)"

					// Only with Caddy's sign-in, which removes a client's own copy
					// of the header: without it, anyone could set one.
					if services[hlet.dashboard].https.auth != _|_ {
						env: DASHBOARD_USER_HEADER: services[hlet.dashboard].https.auth.forwardClaims.preferred_username
						env: DASHBOARD_LOGOUT_PATH: services[hlet.dashboard].https.auth.logoutPath
						if hlet.adminClaims != _|_ {
							env: DASHBOARD_TOKEN_HEADER: services[hlet.dashboard].https.auth.forwardIDToken
						}
					}
				}
			}
		}
	}

	// The dashboard is served behind Caddy, which signs users in. A hidden
	// field, not the service: a condition on what it sets is caught in a
	// cycle and skipped.
	_hletDashboard: {
		if hlet != _|_ if services[hlet.dashboard].https == _|_ {
			https: error("the dashboard, \(hlet.dashboard), needs https: Caddy signs users in in front of it")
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

	// Host, service and workload names are disjoint, so a command's argument
	// names one of them.
	_names: {
		for n, _ in hosts {(n): "host"}
		for n, _ in services {(n): "service"}
		for n, _ in workloads {(n): "workload"}
	}

	// Each host's units with SPIFFE IDs of their own, by workload name: those
	// its modules export (schema.#Exports.spiffe.workloads). A default, not
	// a condition: these feed the entries, and a condition caught in a cycle
	// through them silently skips a host's modules, as it did the test lab's
	// pi01 and pi02.
	_hostWorkloads: {for n, h in hosts {(n): {
		for _, m in h.modules for k, u in *m.#exports.spiffe.workloads | {} {(k): u}

		// hlet, on each host with services, once the lab has hlet.
		if _hletHosts[n] != _|_ {hlet: "hlet.service"}
	}}}

	// Each host's delegated identities, by path and name: those its modules
	// and the workloads on it export (schema.#Exports.spiffe.delegated).
	// Workloads are placed by key, not by a condition on their host, for the
	// reason above.
	_hostDelegated: {
		for n, h in hosts {(n): {for _, m in h.modules for p, ks in *m.#exports.spiffe.delegated | {} for k, _ in ks {(p): (k): {}}}}
		for _, w in workloads {(w.host): {for p, ks in *w.#exports.spiffe.delegated | {} for k, _ in ks {(p): (k): {}}}}
	}

	// Delegated identities' paths and names are valid in a SPIFFE ID. The
	// entries leave out the others, whose error would only say that the entries
	// can't be rendered: this one names the host, the path and the name.
	_delegatedIDs: {for h, d in _hostDelegated {(h): {for p, ks in d for k, _ in ks {(p): (k): {
		let valid = spire.#DelegatedID & {trustDomain: "", path: p, name: k}
		path: valid.path
		name: valid.name
	}}}}}

	// Each host's identities for units, by path, name and unit: those its
	// modules and the workloads on it export
	// (schema.#Exports.spiffe.identities), as _hostDelegated collects its own.
	_hostIdentities: {
		for n, h in hosts {(n): {for _, m in h.modules for p, ks in *m.#exports.spiffe.identities | {} for k, u in ks {(p): (k): (u): {}}}}
		for _, w in workloads {(w.host): {for p, ks in *w.#exports.spiffe.identities | {} for k, u in ks {(p): (k): (u): {}}}}
	}

	// As _delegatedIDs, and each is for one unit of a host: the entries take
	// the first, so that this error, not theirs, names the host, the path and
	// the name.
	_unitIdentities: {for h, d in _hostIdentities {(h): {for p, ks in d for k, us in ks {(p): (k): {
		let valid = spire.#DelegatedID & {trustDomain: "", path: p, name: k}
		path: valid.path
		name: valid.name
		if len(us) > 1 {
			unit: error("host \(h) exports the identity \(p)/\(k) for several units: \(strings.Join([for u, _ in us {u}], ", "))")
		}
	}}}}}

	// The hosts with services, which run hlet once the lab has it.
	_hletHosts: {if hlet != _|_ for _, s in services {(s.host): true}}

	// Each service's units with SPIFFE IDs of their own, by name
	// (schema.#Exports.spiffe.units).
	_serviceUnits: {for n, es in _serviceExports {(n): {
		for e in es for k, u in *e.spiffe.units | {} {(k): u}
	}}}

	// What each service's facets and extensions, or their implementations,
	// export (schema.#Exports), found without naming any. Only their fields:
	// the SPIRE server's core fields hold its entries, which read these.
	_allFacetFields: list.Concat([#FacetFields, #ExtraFacetFields])
	_serviceExports: {for n, s in services {(n): [
		for f in _allFacetFields if s[f] != _|_ {*s[f].#exports | {}},
		for f in _allFacetFields if s[f] != _|_ for _, i in *(s[f] & {}) | {} {*i.#exports | {}},
	]}}
}
