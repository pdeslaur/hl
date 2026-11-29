package schema

// #Image is a fully qualified image reference, so auto-updates know the
// registry.
#Image: =~"^[a-z0-9.-]+\\.[a-z]+/"

// #Sidecars are the images of the containers hl adds to services' pods.
// hl.#Lab sets them for every service: point one at a fork or a mirror.
#Sidecars: {
	// Terminates TLS and checks SSO: Caddy with caddy-pocketid.
	caddy: *"ghcr.io/pdeslaur/caddy-sso:latest" | #Image
	// Runs a Cloudflare tunnel from a token.
	cloudflared: *"docker.io/cloudflare/cloudflared:latest" | #Image
	// Serves a service on the tailnet.
	tailscale: *"docker.io/tailscale/tailscale:stable" | #Image
	// Runs a Cloudflare tunnel whose credentials come from cloudflare-sts.
	cloudflaredSVID: *"ghcr.io/pdeslaur/cloudflared-svid:latest" | #Image
	// Sends a service's email through cloudflare-sts.
	smtpRelay: *"ghcr.io/pdeslaur/smtp-relay:latest" | #Image
	// The mTLS tunnels between services.
	ghostunnel: *"ghcr.io/pdeslaur/ghostunnel:latest" | #Image
	// Fetches a service's derived secrets.
	keybroker: *"ghcr.io/pdeslaur/keybroker:latest" | #Image
	// Relays a service's Matrix messages.
	matrixRelay: *"ghcr.io/pdeslaur/matrix-relay:latest" | #Image
	// Signs a service's OIDC token requests with its SVID.
	oidcRelay: *"ghcr.io/pdeslaur/oidc-relay:latest" | #Image
}
