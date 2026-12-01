package lab

// What every service shares.
services: [string]: {
	host:     *"pi" | string
	timeZone: "America/New_York"
	backup: restic: {
		// A USB disk on the Pi.
		repository: "/srv/backups"
		// Each service's repository password is derived from it and the
		// service's name.
		password: env: "LAB_RESTIC_PASSWORD"
	}
}

// 01's whoami, moved to the tailnet: reached as
// https://whoami.<tailnet>.ts.net, with a certificate from Tailscale, and no
// port published on the Pi.
services: whoami: {
	uid: 2001
	mesh: {
		port: 8080
		tailscale: authKey: env: "LAB_TAILSCALE_AUTHKEY"
	}
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}

services: vaultwarden: {
	uid:     2002
	network: "lan"
	https: {
		port: 8080
		domains: ["vault.example.com"]
		caddy: acme: {
			email: "admin@example.com"
			dns: cloudflare: token: env: "LAB_CLOUDFLARE_DNS_TOKEN"
		}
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
