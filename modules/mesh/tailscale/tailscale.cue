package tailscale

import "github.com/pdeslaur/hl/schema"

// #Tailscale joins the service to the tailnet as
// https://<name>.<tailnet>.ts.net, with Tailscale's certificate, through a
// tailscale sidecar in its pod: tailscaled in userspace, logging in with
// authKey only when its node in the sidecar's volume isn't, and tailscale
// serve proxying HTTPS to mesh.port on localhost. Needs nothing inbound, so
// it works on podman's default network. Restores carry the node, so a moved
// service keeps its name. A service's mesh.tailscale.
//
// It also exposes every other port on the pod's localhost, or the host's on
// a host network, bypassing https.auth, https.bearer and mtls. Limit the node
// to tcp:443 in your tailnet policy. hl warns of risky combinations, but not
// of a single container's other ports, which it can't see.
#Tailscale: {
	authKey: schema.#Secret
	// The sidecar's image.
	image: *"docker.io/tailscale/tailscale:stable" | schema.#Image

	#exports: schema.#Exports & {containers: tailscale: {"image": image, autoUpdate: "registry"}}
}
