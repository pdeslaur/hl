package lab

import "list"

// Fleet-wide invariants, as unification. They live in hidden fields, which
// hl validates along with the rest of the spec.

// Every enabled service exists: referencing a missing one is an evaluation error.
_enabled: [for _, h in hosts for s in h.services {services[s]}]

// Each service runs on exactly one host: a second host for the same key conflicts.
_placement: {for hn, h in hosts for s in h.services {(s): hn}}

// Every defined service is enabled somewhere.
_orphans: {for n, _ in services {(n): _placement[n]}}

// uids are unique: two services with the same uid conflict on the key.
_uids: {for n, s in services {"\(s.uid)": n}}

// Host and service names are disjoint, so a command argument names one or the other.
_names: {
	for n, _ in hosts {(n): "host"}
	for n, _ in services {(n): "service"}
}

// Both ends declare each mTLS edge: a callee's callers, its health callers
// included, call it, and a caller's callees list it among their callers.
// Keys name the edge.
_mtlsCallers: {for n, cs in _callers for c in cs {"\(c)->\(n)": services[c].calls[n]}}
_mtlsCalls: {for n, s in services for c, _ in s.calls {"\(n)->\(c)": list.Contains(_callers[c], n) & true}}
_callers: {for n, s in services if s.mtls != _|_ {
	(n): list.Concat([s.mtls.callers, [if s.mtls.health != _|_ for c in s.mtls.health.callers {c}]])
}}
