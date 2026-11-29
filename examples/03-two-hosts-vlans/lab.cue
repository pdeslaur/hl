package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/chrony"
	"github.com/pdeslaur/hl/modules/nfs"
	"github.com/pdeslaur/hl/modules/sshd"
)

hl.#Lab

networks: {
	dmz: vlan:  10
	apps: vlan: 60
}

// GAP(03.4): every host's own layer, as a pattern constraint.
hosts: [string]: {
	// GAP(03.3): no cert: domains.
	modules: {
		time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
		ssh: sshd.#SSHD
		nas: nfs.#NFS & {
			server: "nas.home.arpa"
			mounts: "/mnt/nas/backups": {description: "NAS backups share", export: "/export/backups"}
		}
	}
	// GAP(03.1): no netplan or networkmanager instance. Each host's link
	// carries the VLANs of the services placed on it, through the module its
	// platform uses.
}

hosts: pi01: {
	platform: schema.#RaspberryPi
	ssh: host: "pi01.home.arpa"
	modules: nas: mounts: "/mnt/nas/media": {
		description: "NAS media share"
		export:      "/export/media"
		options:     "ro,hard,_netdev"
	}
}

hosts: pi02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "pi02.home.arpa"
	link: "end0"
	// Under MicroOS's read-only root.
	modules: nas: tmpfs: "/mnt"
}

services: [string]: {
	timeZone: "America/New_York"
	backup: {
		repository: "/mnt/nas/backups/services"
		password: op: "op://Lab/Restic/password"
	}
	https?: acme: _acme
}

_acme: {
	email: "admin@example.com"
	dns: cloudflare: token: op: "op://Lab/Cloudflare/dns-token"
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
	}
	noBackup: ["cache"]
	containers: app: {
		image: "docker.io/jellyfin/jellyfin:10"
		volumes: {
			"/config": "config"
			"/cache":  "cache"
			// GAP(03.2): only pi01 mounts it; hl checks the service's host does.
			"/media": "/mnt/nas/media:ro"
		}
	}
}
