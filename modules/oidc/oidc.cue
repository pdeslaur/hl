package oidc

import "github.com/pdeslaur/hl/schema"

// #Extension extends a service with its oidc field.
#Extension: {
	// Authenticates the app's own OIDC client with the service's JWT-SVID,
	// for an app that can only send a client secret: an oidc-relay sidecar,
	// the container oidc, serves the issuer's discovery document at
	// http://127.0.0.1:8095/.well-known/openid-configuration with its token
	// endpoint replaced by the sidecar's, which sends the app's token
	// requests on with an SVID in place of the secret. The app takes that
	// discovery URL apart from the issuer, keeps a placeholder secret if it
	// insists on one, and lists oidc in after when it discovers only as it
	// starts. The client trusts the SVID through a federated identity.
	oidc?: #OIDC
	let relay = oidc

	// The core's containers, in scope.
	containers?: _
	if oidc != _|_ {
		workloadidentity: {}
		containers: oidc: {
			image: relay.image
			env: ISSUER: relay.issuer
			workloadAPI: true
			notify:      "true"
		}
	}
}

#OIDC: {
	issuer: =~"^https://"
	// The sidecar's image.
	image: *"ghcr.io/pdeslaur/oidc-relay:latest" | schema.#Image
}
