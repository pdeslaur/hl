package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
)

// A cloud instance with no public SSH, reached through its provider's bastion,
// forwarding Jellyfin's HTTPS from the internet over WireGuard: video can't go
// through a Cloudflare tunnel. hl gives each forwarded service its tunnel
// addresses, from its uid, and wires both ends; public keys come from
// wireguard/<name>.pub, which hl writes when a host first generates its key.
// The tunnels' addresses: services' under the lab's own unique local prefix.
wireguard: ipv6: "fd12:3456:789a"

hosts: edge: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: {
		host: "10.20.0.10"
		user: "ubuntu"
		bastion: oci.#Bastion & {
			id:     "ocid1.bastion.oc1.iad.example"
			region: "us-ashburn-1"
		}
	}
	modules: "forwarder": wireguard.#Forwarder & {
		endpoint: "203.0.113.10"
		ports: tcp: "443": "jellyfin"
		sshFrom: ["10.20.0.0/24"]
		allowCountries: ["ca", "us"]
	}
}

// The forwarder passes TCP alone.
services: jellyfin: https: http3: false

// Paperless, reached from outside through a locally-managed Cloudflare
// tunnel, its credentials from cloudflare-sts.
services: paperless: edge: cloudflared: id: "11111111-1111-4111-8111-111111111111"
