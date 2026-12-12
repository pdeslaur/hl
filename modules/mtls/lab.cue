package mtls

import (
	"list"

	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// #LabWiring wires mTLS callers and calls across a lab's services and hosts,
// and checks that both ends of every mTLS edge agree.
#LabWiring: {
	hosts: [string]:    _
	services: [string]: _
	identity?: _

	let _hosts = hosts
	let _identity = identity

	services: [Name=string]: {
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
	}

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

	// Each host's units with SPIFFE IDs of their own, by workload name.
	_hostWorkloads: {for n, h in hosts {(n): {for _, m in h.modules for k, u in *m.#exports.spiffe.workloads | {} {(k): u}}}}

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
	_mtlsCalls: {for n, s in services if s.mtls.calls != _|_ for c, _ in s.mtls.calls {"\(n)->\(c)": list.Contains(_callers[c], n) & true}}
}
