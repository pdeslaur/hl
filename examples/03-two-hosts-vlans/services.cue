package lab

services: [string]: {
	host:     *"pi" | string
	timeZone: "America/New_York"
	// Backups move from the Pi's disk to the NAS.
	backup: restic: {
		repository: nfs: share: "backups"
		password: op: "op://Lab/Restic/password"
	}
	https?: caddy: acme: {
		email: "admin@example.com"
		dns: cloudflare: token: op: "op://Lab/Cloudflare/dns-token"
	}
}

services: whoami: {
	uid: 2001
	mesh: {
		port: 8080
		tailscale: authKey: op: "op://Lab/Tailscale/auth-key"
	}
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}

services: vaultwarden: {
	// On the Pi in 02: `hl move vaultwarden` moves it here, with its data.
	host:    "srv01"
	uid:     2002
	network: "lan"
	https: {
		port: 8080
		domains: ["vault.example.com"]
	}
	secrets: ADMIN_TOKEN: op: "op://Lab/Vaultwarden/admin-token"
	containers: app: {
		image: "docker.io/vaultwarden/server:1"
		env: {
			ROCKET_ADDRESS:  "127.0.0.1"
			ROCKET_PORT:     "8080"
			DOMAIN:          "https://vault.example.com"
			SIGNUPS_ALLOWED: "false"
		}
		secrets: ["ADMIN_TOKEN,type=env"]
		volumes: "/data": "data"
	}
}

services: jellyfin: {
	host:    "srv01"
	uid:     2003
	network: "dmz"
	https: {
		port: 8096
		domains: ["media.example.com"]
		// Clients that read ahead, then pause.
		timeouts: send: "5m"
	}
	backup: exclude: ["cache"]
	containers: app: {
		image: "docker.io/jellyfin/jellyfin:10"
		volumes: {
			"/config": "config"
			"/cache":  "cache"
			// Mounted on whichever host runs Jellyfin.
			"/media": nfs: {share: "media", ro: true}
		}
	}
}
