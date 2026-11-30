package https

import "github.com/pdeslaur/hl/schema"

// #HTTPS is what every proxy serving the service over HTTPS shares: it
// obtains certificates for domains and proxies them to port on localhost.
// A service's https field adds one key naming the proxy, such as caddy.
#HTTPS: {
	port: int & >0 & <65536
	domains: [string, ...string]
	// Paths the proxy sends to other ports of the pod rather than port, in
	// order. Not with auth, which they would bypass.
	routes: *[] | [...{
		port: int & >0 & <65536
		paths: [string, ...string]
	}]
	// Serves HTTP/3, over UDP on the same port, and advertises it; without
	// it, only HTTP/1.1 and HTTP/2, as behind an edge carrying TCP alone.
	http3: *true | bool
	timeouts: {
		// How long the proxy lets a write to a client stall before closing
		// the connection, reset on every write that makes progress, such as
		// Caddy's write_idle. Without it, the proxy's default.
		send?: =~"^[0-9]+[smh]$"
	}
	auth?: #Auth
}

// #Auth puts the service behind SSO through PocketID. Each service registers its own
// OIDC client, which the proxy authenticates as with either:
// - clientSecret: the client's secret, read from a podman secret;
// - clientAssertion: "spiffe": the service's JWT-SVID, its audience the
//   issuer, which the proxy fetches from the Workload API for each code
//   exchange and PocketID accepts through the client's federated identity.
//   Implies workloadidentity.
#Auth: {
	issuer:   string
	clientID: string
	// Each excludes the other's field: CUE leaves an embedded disjunct open.
	{clientSecret: schema.#Secret, clientAssertion?: _|_} | {clientAssertion: "spiffe", clientSecret?: _|_}

	// Paths that skip auth, e.g. "/api/v3/*".
	bypassPaths: *[] | [...string]
	// Query parameters that skip auth when they have these values.
	bypassQuery: [string]: string
	// Headers that skip auth together: a request skips it only when it has
	// every one of them, with these values.
	bypassHeaders: [string]: schema.#Secret
	// Headers set on authenticated requests before they reach the service.
	setHeaders: [string]: schema.#Secret
	// The only paths needing auth, e.g. "/login/*", besides the OIDC
	// callback, /auth/callback: every other path reaches the service without
	// it, for an app whose clients can't sign in through a browser. Not with
	// the bypasses or touchIcon, which assume the opposite.
	paths: *[] | [...=~"^/"]
	if len(paths) > 0 {
		bypassPaths: []
		bypassQuery: close({})
		bypassHeaders: close({})
		touchIcon?: _|_
	}
	// Claims of the user's ID token set as headers on authenticated
	// requests, by claim, e.g. preferred_username: "X-User". A client's own
	// copy of the header is removed from every request, authenticated or
	// not, so the service can trust it wherever it reads it.
	forwardClaims: [string]: =~"^[A-Za-z0-9-]+$"
	// A path signing the user out, here and of PocketID, e.g. "/logout":
	// PocketID then returns the browser to the site's root, which has to be
	// among the client's logout callback URLs, or it asks the user instead.
	logoutPath?: =~"^/"
	// Shares the session cookie with sibling domains: example.com covers
	// a.example.com and b.example.com. Only services sharing a client can
	// share it, as the cookie is an ID token for that client.
	cookieDomain?: string
	// Renews an expired session with PocketID's refresh token instead of
	// redirecting to log in, which breaks the app's fetches, form posts and
	// WebSockets.
	refresh: *true | bool
	// The app's icon, e.g. "/img/icon.png", served without SSO at
	// /apple-touch-icon.png, for apps whose pages don't name one: Safari asks
	// there for its favorites' icons, and would get PocketID's.
	touchIcon?: =~"^/"
}
