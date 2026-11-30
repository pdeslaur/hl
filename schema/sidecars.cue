package schema

// #Image is a fully qualified image reference, so auto-updates know the
// registry.
#Image: =~"^[a-z0-9.-]+\\.[a-z]+/"

// #Sidecars are the images of the containers hl adds to services' pods.
// hl.#Lab sets them for every service: point one at a fork or a mirror.
#Sidecars: {
	// Fetches a service's derived secrets, and derives them in the SPIRE
	// server's pod.
	keybroker: *"ghcr.io/pdeslaur/keybroker:latest" | #Image
	// Reconciles the SPIRE server's registration entries with the lab's.
	spireEntries: *"ghcr.io/pdeslaur/spire-entries:latest" | #Image
}
