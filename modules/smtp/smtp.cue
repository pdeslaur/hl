package smtp

import "github.com/pdeslaur/hl/schema"

// #Extension extends a service with its smtp field.
#Extension: {
	// Sends the app's email through cloudflare-sts: an smtp-relay sidecar,
	// the container smtp, listens on 127.0.0.1:2525, without
	// authentication, and sends as the broker's <spiffeID>:email profile,
	// with the service's JWT-SVIDs.
	smtp?: #SMTP

	// It acts as the service's SPIFFE ID.
	if smtp != _|_ {workloadidentity: {}}
}

#SMTP: {
	// The sidecar's image.
	image: *"ghcr.io/pdeslaur/smtp-relay:latest" | schema.#Image
}
