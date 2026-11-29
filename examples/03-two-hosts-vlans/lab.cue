package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/chrony"
	"github.com/pdeslaur/hl/modules/sshd"
)

hl.#Lab

networks: {
	dmz: macvlan: vlan:  10
	apps: macvlan: vlan: 60
}

// The NAS that services' shares and backups come from.
nas: server: "nas.home.arpa"

// Every host's own layer. hl adds the rest from the services placed on it:
// netns, restic, a VLAN interface for each of their networks, and their NFS
// mounts.
hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}

hosts: pi01: {
	platform: schema.#RaspberryPi
	ssh: host: "pi01.home.arpa"
}

hosts: pi02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "pi02.home.arpa"
	link: "end0"
}

services: [string]: {
	timeZone: "America/New_York"
	backup: {
		repository: nfs: export: "/export/backups"
		password: op: "op://Lab/Restic/password"
	}
	https?: acme: {
		email: "admin@example.com"
		dns: cloudflare: token: op: "op://Lab/Cloudflare/dns-token"
	}
}

services: whoami: {
	host:    "pi02"
	uid:     2001
	network: "apps"
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}

services: vaultwarden: {
	// Moves to pi02 with `hl move vaultwarden` once this changes.
	host:    "pi01"
	uid:     2002
	network: "dmz"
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
	host:    "pi01"
	uid:     2003
	network: "dmz"
	https: {
		port: 8096
		domains: ["media.example.com"]
		// Clients that read ahead, then pause.
		caddy: writeIdle: "5m"
	}
	noBackup: ["cache"]
	containers: app: {
		image: "docker.io/jellyfin/jellyfin:10"
		volumes: {
			"/config": "config"
			"/cache":  "cache"
			// Mounted on whichever host runs Jellyfin.
			"/media": nfs: {export: "/export/media", ro: true}
		}
	}
}
