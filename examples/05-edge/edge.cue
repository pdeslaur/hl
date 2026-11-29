package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/modules/forwarder"
)

// A cloud instance with no public SSH, reached through its provider's bastion,
// forwarding Jellyfin's HTTPS from the internet over WireGuard: video can't go
// through a Cloudflare tunnel.
hosts: edge: {
	platform: schema.#VPS
	ssh: {
		host: "10.20.0.10"
		user: "ubuntu"
		bastion: oci.#Bastion & {
			id:     "ocid1.bastion.oc1.iad.example"
			region: "us-ashburn-1"
		}
	}
	modules: "forwarder": forwarder.#Forwarder & {
		publicKey: "WIAVJVKsQ2xTzD4BA0K1GtBOFMGkdktNDCVfRHh4mx0="
		endpoint:  "203.0.113.10"
		ports: tcp: "443": "jellyfin"
		sshFrom: ["10.20.0.0/24"]
		allowCountries: ["ca", "us"]
		// GAP(05.1): no address or peers. hl assigns each forwarded service its
		// tunnel addresses from its uid, and wires both ends.
	}
}

services: jellyfin: {
	// GAP(05.1): the peer, addresses and ports come from the forwarder naming
	// it. The service sets its public key once its host generated it.
	wireguard: publicKey: "dGhpcyBpcyBub3QgYSByZWFsIGtleSwganVzdCB0ZXN0="
	// The forwarder passes TCP alone.
	https: http3: false
}

// Paperless, reached from outside through a locally-managed Cloudflare
// tunnel, its credentials from cloudflare-sts.
services: paperless: https: tunnel: id: "00000000-0000-4000-8000-000000000005"
