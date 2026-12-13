package ghostunnel

import "github.com/pdeslaur/hl/schema"

// #Ghostunnel carries the service's mTLS through ghostunnel sidecars in its
// pod, each fetching the service's SVID from its host's SPIRE agent: mtls,
// a server for the callers allowed everything; mtls-<caller>, a server for
// each limited caller, or mtls-<port> for limited callers sharing a port,
// and for each caller setting socket; and mtls-<callee>, a client for each
// call. A service's mtls.ghostunnel.
#Ghostunnel: {
	// The sidecars' image.
	image: *"ghcr.io/pdeslaur/ghostunnel:latest" | schema.#Image

	// The service's mtls callers and calls, which facets.cue passes, naming
	// the sidecars.
	#mtls: {
		callers: [string]: _
		calls: [string]: _
	}

	let _callers = #mtls.callers
	let _limited = {for n, c in _callers if c.get != _|_ || c.requests != _|_ {(n): c}}
	let _allowed = [for n, c in _callers if c.get == _|_ && c.requests == _|_ && c.socket == _|_ {n}]
	_sidecars: {
		if len(_allowed) > 0 {mtls: _}
		for n, c in _limited {
			let shared = [for m, d in _limited if c.port != _|_ if (*d.port | 0) == c.port {m}]
			if len(shared) <= 1 {"mtls-\(n)": _}
			if len(shared) > 1 {"mtls-\(c.port)": _}
		}
		for n, c in _callers if c.socket != _|_ {"mtls-\(n)": _}
		for n, _ in #mtls.calls {"mtls-\(n)": _}
	}
	#exports: schema.#Exports & {containers: {for n, _ in _sidecars {(n): {"image": image, autoUpdate: "registry"}}}}
}
