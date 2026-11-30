package caddy

import "github.com/pdeslaur/hl/schema"

// #Caddy serves the service over HTTPS through a Caddy sidecar, its
// certificates as acme says, kept in the sidecar's volume: a service's
// https.caddy.
#Caddy: {
	// The Caddy sidecar's image: Caddy with caddy-pocketid.
	image: *"ghcr.io/pdeslaur/caddy-sso:latest" | schema.#Image
	acme: #ACME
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
//   allows, with no token stored anywhere. Implies workloadidentity and
//   needs cloudflareSTS.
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
