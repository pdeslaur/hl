package mtls

// #MTLS is what every mTLS implementation shares: the service calls and is
// called by others over mutual TLS, each end authenticated by its SPIFFE
// ID. A service's mtls field adds one key naming the implementation, such
// as ghostunnel. Implies workloadidentity.
//
// callers are the services allowed to call this one, by name, each listing
// it in its calls: a listener on port authenticates them and forwards to
// target on 127.0.0.1.
//
// A caller setting get is allowed only a GET of those paths: the listener
// on its port forwards to the service's https proxy, which sends
// target that request alone, its path exactly one of get, without a query
// or a body, and refuses anything else. Needs https, and the service can't
// call that caller too. port is needed only for the callers without get,
// requests or socket.
//
// A caller setting requests instead is limited the same way, through the
// listener on its port, to the requests matching one of them: its method,
// and its path, exactly or, ending in *, by prefix. Their queries and
// bodies pass, unless query is set: it replaces every request's query
// string, so a caller can't add arguments of its own. An empty query, {},
// removes them all. dropHeaders removes request headers by name, or by
// prefix ending in *, before the request reaches target. A caller setting
// get or requests can set a target of its own, which the proxy sends its
// requests to instead, like a second listener of the app's for it alone.
// Limited callers setting the same port share its listener, limited alike:
// the proxy can't tell them apart.
//
// A caller setting socket instead has a listener of its own on its port,
// forwarding to a unix socket at path in volume, one of the service's named
// volumes: only the containers mounting that volume reach the socket, not
// the whole pod, as with target on 127.0.0.1. The caller's calls set
// localPort, which has no target to default to.
//
// A caller that is a host's unit rather than a service, a workload a host
// module registers or hl's own hlet, names it by host: {name, unit}, and
// hl.#Lab derives its id from it.
//
// calls are the services this one calls, by name, each listing it in its
// callers: a client for each listens on 127.0.0.1:localPort and connects to
// address, accepting only spiffeID, and the pod resolves the callee's name
// to 127.0.0.1, so the app calls http://<callee>:<localPort>. hl.#Lab
// derives address and spiffeID, and defaults localPort to the target the
// callee forwards to: the caller's own, or its target.
#MTLS: {
	// The name callers dial on a macvlan network, <name>.<domain> by
	// default, for a service whose DNS name is another.
	dnsName?: =~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"
	port?:    int & >=1024 & <65536
	target?:  int & >0 & <65536
	callers?: [string]: {
		// The caller's SPIFFE ID, which hl.#Lab derives for a service or a
		// host's unit.
		id: =~"^spiffe://"
		// A unit of a host's own rather than a service: a workload a host
		// module registers, such as logs.journal's journal-upload, or hlet,
		// on a host that runs it. Its ID is
		// spiffe://<trust domain>/host/<name>/<unit>.
		host?: {
			name: string
			unit: string
		}
		port?:   int & >=1024 & <65536
		target?: int & >0 & <65536
		get?: [=~"^/[A-Za-z0-9/._-]*$", ...=~"^/[A-Za-z0-9/._-]*$"]
		requests?: [#Request, ...#Request]
		query?: [=~"^[A-Za-z0-9_.-]+$"]: string
		dropHeaders?: [=~"^[A-Za-z0-9-]+\\*?$", ...=~"^[A-Za-z0-9-]+\\*?$"]
		socket?: #Socket
	}
	calls?: [string]: {
		localPort: int & >=1024 & <65536
		address:   =~":[0-9]+$"
		spiffeID:  =~"^spiffe://"
	}
}

// #Socket is a unix socket a container serves: path, relative, inside the
// service's named volume volume.
#Socket: {
	volume: =~"^[a-z0-9-]+$"
	path:   =~"^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$"
}

// #Request is a request an mTLS caller is allowed: its method, and its path,
// exactly or, ending in *, by prefix. The path matches percent-decoded,
// case included, and one with a . or .. segment is refused.
#Request: {
	method: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE"
	path:   =~"^/[A-Za-z0-9/._-]*\\*?$"
}
