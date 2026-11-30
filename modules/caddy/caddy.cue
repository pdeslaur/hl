package caddy

import "github.com/pdeslaur/hl/schema"

// #HTTPS adds a Caddy sidecar obtaining certificates for domains, as acme
// says, and proxying them to port on localhost, and optionally a cloudflared
// sidecar connecting the pod to a Cloudflare tunnel.
#HTTPS: {
	port: int & >0 & <65536
	domains: [string, ...string]
	// Paths the sidecar sends to other ports of the pod rather than port, in
	// order. Not with auth, which they would bypass.
	routes: *[] | [...{
		port: int & >0 & <65536
		paths: [string, ...string]
	}]
	// Serves HTTP/3, over UDP on the same port, and advertises it; without
	// it, only HTTP/1.1 and HTTP/2, as behind a forwarder of TCP alone.
	http3: *true | bool
	timeouts: {
		// How long the proxy lets a write to a client stall before closing
		// the connection, reset on every write that makes progress: Caddy's
		// write_idle. Without it, Caddy's default of 1 minute.
		send?: =~"^[0-9]+[smh]$"
	}
	// The Caddy sidecar's image: Caddy with caddy-pocketid.
	image: *"ghcr.io/pdeslaur/caddy-sso:latest" | schema.#Image
	acme: #ACME
	auth?: #Auth
	// Connects the service to a Cloudflare tunnel through a cloudflared
	// sidecar, either:
	// - token: the tunnel's token in a podman secret, its public hostnames,
	//   and where they point in the pod, configured in Cloudflare;
	// - id: a locally-managed tunnel, whose credentials the sidecar gets
	//   from cloudflare-sts for the broker's <spiffeID>:tunnel profile at
	//   each start, and whose ingress sends each of domains to the Caddy
	//   sidecar. Implies spiffe.
	tunnel?: {
		token: schema.#Secret
		id?:   _|_
		// cloudflared's image.
		image: *"docker.io/cloudflare/cloudflared:latest" | schema.#Image
	} | {
		id:     =~"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
		token?: _|_
		// cloudflared's image, fetching its credentials from cloudflare-sts.
		image: *"ghcr.io/pdeslaur/cloudflared-svid:latest" | schema.#Image
	}
}

// #ACME is where the Caddy sidecar gets its certificates, either:
// - dns: from Let's Encrypt, answering DNS-01 challenges, which need nothing
//   inbound, through one provider;
// - internal: from Caddy's own CA, which clients must trust.
// Each excludes the other's field: CUE leaves an embedded disjunct open.
#ACME: {
	{
		// The ACME account's email, for Let's Encrypt's notices.
		email?: string
		dns: #ACMEDNS
		internal?: _|_
	} | {
		internal: {}
		email?: _|_
		dns?:   _|_
	}
}

// #ACMEDNS answers DNS-01 challenges through one provider:
// - cloudflare: Cloudflare's API with a token limited to the zone's DNS;
// - cloudflareSTS: cloudflare-sts, as the broker's <spiffeID>:acme profile
//   allows, with no token stored anywhere. Implies spiffe and needs
//   cloudflareSTS.
// The rest are Caddy's tls block's directives of the same names. Without
// them, Caddy asks the zone's nameservers for a challenge's TXT record every
// 2 seconds, for up to 2 minutes, before Let's Encrypt looks: a network whose
// DNS lags behind the zone's needs more time.
#ACMEDNS: {
	{cloudflare: {token: schema.#Secret}, cloudflareSTS?: _|_} | {cloudflareSTS: {}, cloudflare?: _|_}
	resolvers?: [string, ...string]
	propagationDelay?:   =~"^[0-9]+[smh]$"
	propagationTimeout?: =~"^([0-9]+[smh]|-1)$"
}

// #Auth puts the service behind PocketID SSO. Each service registers its own
// OIDC client, which the sidecar authenticates as with either:
// - clientSecret: the client's secret, read from a podman secret;
// - clientAssertion: "spiffe": the service's JWT-SVID, its audience the
//   issuer, which the sidecar fetches from the Workload API for each code
//   exchange and PocketID accepts through the client's federated identity.
//   Implies spiffe.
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
