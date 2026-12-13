package caddy

import (
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/schema"
)

// #Caddy serves the service over HTTPS through a Caddy sidecar, its
// certificates as acme says, kept in the sidecar's volume: a service's
// https.caddy.
#Caddy: {
	// The Caddy sidecar's image: Caddy with caddy-pocketid.
	image: *"ghcr.io/pdeslaur/caddy-sso:latest" | schema.#Image
	acme:  #ACME

	#exports: schema.#Exports & {containers: proxy: {"image": image, autoUpdate: "registry"}}
}

// #ACME is where the Caddy sidecar gets its certificates, either:
// - dns: from Let's Encrypt, answering DNS-01 challenges, which need nothing
//   inbound, through one provider, as schema.#ACMEDNS says: resolvers,
//   propagationDelay and propagationTimeout are Caddy's tls block's
//   directives of the same names, and generic's provider is a Caddy module,
//   dns.providers.<provider>, which the sidecar's image has a plugin for;
// - internal: from Caddy's own CA, which clients must trust.
// Each excludes the other's field: CUE leaves an embedded disjunct open.
#ACME: {
	{
		// The ACME account's email, for Let's Encrypt's notices.
		email?:    string
		dns:       certs.#ACMEDNS
		internal?: _|_
	} | {
		internal: {}
		email?: _|_
		dns?:   _|_
	}
}
