package tailscale

import "github.com/pdeslaur/hl/schema"

// #Tailnet serves the service on the tailnet as
// https://<name>.<tailnet>.ts.net, with Tailscale's certificate, through a
// tailscale sidecar in its pod: tailscaled in userspace, logging in with
// authKey only when its node in the sidecar's volume isn't, and tailscale
// serve proxying HTTPS to port on localhost. Needs nothing inbound, so it
// works on podman's default network. Restores carry the node, so a moved
// service keeps its name.
#Tailnet: {
	port:    int & >0 & <65536
	authKey: schema.#Secret
	// The sidecar's image.
	image: *"docker.io/tailscale/tailscale:stable" | schema.#Image
}
