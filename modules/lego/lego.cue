package lego

import "github.com/pdeslaur/home-infra/hl/schema"

// #Lego obtains a certificate from Let's Encrypt with a DNS-01 challenge
// solved through dns01proxy, and renews it daily, from a BusyBox init script or a systemd timer.
#Lego: {
	module:     "lego"
	home:       *"/userdata/lego" | =~"^/"
	// Init script running the renewal loop, on a BusyBox init host.
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	// Name of the systemd service and timer renewing it, on a systemd host.
	unit: *"lego-renew" | =~"^[a-z0-9-]+$"
	domains: [string, ...string]
	email: string
	dns01proxy: {
		url: string
		// The account, also the HMAC message deriving its password from key.
		user: string
		key:  schema.#Secret
	}
	// The lego release for the host's architecture.
	release: schema.#Artifact
	// Script lego runs after issuing a certificate.
	deployHook?: =~"^/"
}
