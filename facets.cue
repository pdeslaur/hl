package hl

import (
	"github.com/pdeslaur/hl/modules/caddy"
	"github.com/pdeslaur/hl/modules/restic"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/tailscale"
	wg "github.com/pdeslaur/hl/modules/wireguard"
)

// #Service is a service: service.#Service, its pod, and a field for each
// facet hl's modules register, its options. Each package defines its facet's
// options beside its Go code. A package named like its facet's field is
// imported under another name: the field would hide it.
#Service: {
	service.#Service
	backup?:    restic.#Backup
	https?:     caddy.#HTTPS
	tailnet?:   tailscale.#Tailnet
	wireguard?: wg.#WireGuard

	// Caddy acting through cloudflare-sts, or signing in with the service's
	// JWT-SVID; cloudflared fetching a tunnel's credentials.
	if https.acme.dns.cloudflareSTS != _|_ || https.auth.clientAssertion != _|_ || https.tunnel.id != _|_ {
		spiffe: {}
	}
}
