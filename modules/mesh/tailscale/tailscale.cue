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
// a host network: Tailscale forwards a connection to any port but 443 to the
// same port on 127.0.0.1. Peers your tailnet policy lets reach those ports
// bypass https.auth, https.bearer and mtls, and reach every container. Limit
// the node to tcp:443 in your tailnet policy. hl warns of a service using
// those, a host network or several containers, but can't see the policy, so
// the warning stays, nor which ports an app opens, so it doesn't warn of a
// single container's.
#Tailscale: {
	authKey: schema.#Secret
	// The sidecar's image.
	image: *"docker.io/tailscale/tailscale:stable" | schema.#Image

	#exports: schema.#Exports & {containers: tailscale: {"image": image, autoUpdate: "registry"}}
}
