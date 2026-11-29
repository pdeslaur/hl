package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

networks: lan: {}

hosts: pi: {
	platform: schema.#RaspberryPi
	ssh: host: "pi.home.arpa"
	// GAP(01.3): restic's host module comes from the services backing up here.
}

// GAP(02.3): what every service shares, as a pattern constraint.
services: [string]: {
	host:     *"pi" | string
	network:  *"lan" | string
	timeZone: "America/New_York"
	backup: {
		repository: "/srv/backups"
		// GAP(02.1): a secret from the environment hl runs in.
		// GAP(02.4): each service's repository password is derived from it.
		password: env: "LAB_RESTIC_PASSWORD"
	}
}

// GAP(02.2): ACME through a DNS provider's API, without cloudflare-sts.
_acme: {
	email: "admin@example.com"
	dns: cloudflare: token: env: "LAB_CLOUDFLARE_DNS_TOKEN"
}

services: whoami: {
	uid: 2001
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}

services: vaultwarden: {
	uid: 2002
	https: {
		port: 8080
		domains: ["vault.example.com"]
		acme: _acme
		// GAP(02.5): the Caddy sidecar's image is a default the lab may override.
	}
	containers: app: {
		image: "docker.io/vaultwarden/server:1"
		env: {
			ROCKET_ADDRESS:  "127.0.0.1"
			ROCKET_PORT:     "8080"
			DOMAIN:          "https://vault.example.com"
			SIGNUPS_ALLOWED: "false"
		}
		volumes: "/data": "data"
	}
}
