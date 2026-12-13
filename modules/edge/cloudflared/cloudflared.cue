package cloudflared

import "github.com/pdeslaur/hl/schema"

// #Cloudflared connects the service to a Cloudflare tunnel through a
// cloudflared sidecar, carrying HTTP alone, not edge.ports, either:
// - token: the tunnel's token in a podman secret, its public hostnames, and
//   where they point in the pod, configured in Cloudflare, not edge.domains;
// - id: a locally-managed tunnel, whose credentials the sidecar gets from
//   cloudflare-sts for the broker's <spiffeID>:tunnel profile at each
//   start, and whose ingress sends each of edge.domains to the service's
//   https proxy, which serves it with its certificate and its SSO, or
//   without https, to port. Implies workloadidentity.
// It needs nothing inbound, nor a macvlan network of its own. A service's
// edge.cloudflared.
#Cloudflared: {
	token: schema.#Secret
	id?:   _|_
	// cloudflared's image.
	image: *"docker.io/cloudflare/cloudflared:latest" | schema.#Image

	#exports: schema.#Exports & {containers: cloudflared: {"image": image, autoUpdate: "registry"}}
} | {
	id:     =~"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
	token?: _|_
	// Where edge.domains point in the pod, without https.
	port?: int & >0 & <65536
	// cloudflared's image, fetching its credentials from cloudflare-sts.
	image: *"ghcr.io/pdeslaur/cloudflared-svid:latest" | schema.#Image

	#exports: schema.#Exports & {containers: cloudflared: {"image": image, autoUpdate: "registry"}}
}
