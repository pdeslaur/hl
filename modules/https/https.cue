package https

import "github.com/pdeslaur/hl/schema"

// #HTTPS is what every proxy serving the service over HTTPS shares: it
// obtains certificates for domains and proxies them to port on localhost.
// A service's https field adds one key naming the proxy, such as caddy.
#HTTPS: {
	port: int & >0 & <65536
	domains: [string, ...string]
	// Paths the proxy sends to other ports of the pod rather than port, in
	// order. Not with auth or bearer, which they would bypass.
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
	auth?:   #Auth
	bearer?: #Bearer
	if bearer != _|_ {auth?: _|_}
}

// #Auth puts the service behind SSO through the lab's OIDC issuer. Each
// service registers its own OIDC client, which the proxy authenticates as
// with either:
// - clientSecret: the client's secret, read from a podman secret;
// - clientAssertion: "spiffe": the service's JWT-SVID, its audience the
//   issuer, which the proxy fetches from the Workload API for each code
//   exchange, for an issuer accepting it, the lab's sso.kind: "pocketid",
//   through the client's federated identity. Implies workloadidentity.
#Auth: {
	// The lab's sso.issuer, unless set.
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
	// callback at callbackPath: every other path reaches the service without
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
	// Scopes to ask the issuer for besides openid, email and profile, such as
	// groups. Users already signed in get them once they sign in again. Needs
	// caddy-pocketid 0.6.0.
	scopes?: [=~"^[A-Za-z0-9:/._-]+$", ...=~"^[A-Za-z0-9:/._-]+$"]
	// The header set to the user's ID token on authenticated requests, for a
	// service proving to another one who is signed in. As with forwardClaims, a
	// client's own copy is removed from every request. Whoever holds the token
	// can pass for the user until it expires: only for a service that needs it.
	// Needs caddy-pocketid 0.6.0.
	forwardIDToken?: =~"^[A-Za-z0-9-]+$"
	// Where the issuer returns the browser after signing in, when the
	// service serves the default, /auth/callback, itself: the client's
	// callback URL.
	callbackPath?: =~"^/"
	// A path signing the user out, here and of the issuer, e.g. "/logout":
	// the issuer then returns the browser to the site's root, which has to
	// be among the client's logout callback URLs, or it asks the user
	// instead.
	logoutPath?: =~"^/"
	// Shares the session cookie with sibling domains: example.com covers
	// a.example.com and b.example.com. Only services sharing a client can
	// share it, as the cookie is an ID token for that client.
	cookieDomain?: string
	// Renews an expired session with the issuer's refresh token instead of
	// redirecting to log in, which breaks the app's fetches, form posts and
	// WebSockets.
	refresh: *true | bool
	// The app's icon, e.g. "/img/icon.png", served without SSO at
	// /apple-touch-icon.png, for apps whose pages don't name one: Safari asks
	// there for its favorites' icons, and would get the issuer's.
	touchIcon?: =~"^/"
}

// #Bearer accepts the issuer's access tokens for resource, from clients
// that aren't browsers, such as MCP clients. In PocketID, resource is an API
// the clients have user-delegated access to.
#Bearer: {
	// The lab's sso.issuer, unless set.
	issuer: string
	// The audience access tokens must name.
	resource: =~"^https://[^#]+$"
	// By the tokens' client_id claim.
	clientIDs: [string, ...string]
	// Token claims set as headers, e.g. sub: "X-User".
	forwardClaims: [string]: =~"^[A-Za-z0-9-]+$"
}

// #SSO is the lab's single sign-on: the OIDC issuer every service's
// https.auth signs users in with, which is the lab's own service. kind
// names the issuer's software, enabling what it supports beyond OIDC.
#SSO: {
	issuer: =~"^https://"
	// pocketid accepts a client's JWT-SVID as its credential, which
	// https.auth.clientAssertion: "spiffe" uses.
	kind: *"oidc" | "pocketid"
}
