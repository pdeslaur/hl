package ghostunnel

import "github.com/pdeslaur/hl/schema"

// #Ghostunnel carries the service's mTLS through ghostunnel sidecars in its
// pod, each fetching the service's SVID from its host's SPIRE agent: mtls,
// a server for the callers allowed everything; mtls-<caller>, a server for
// each limited caller; and mtls-<callee>, a client for each call. A
// service's mtls.ghostunnel.
#Ghostunnel: {
	// The sidecars' image.
	image: *"ghcr.io/pdeslaur/ghostunnel:latest" | schema.#Image
}
