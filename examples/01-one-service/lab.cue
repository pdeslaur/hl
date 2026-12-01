package lab

import "github.com/pdeslaur/hl"

// Checks the whole lab against hl's schema.
hl.#Lab

hosts: {
	pi: {
		// Raspberry Pi OS: Debian, its network managed by NetworkManager.
		platform: {
			arch:      "arm64"
			stateDir:  "/var/lib/hl"
			init:      "systemd"
			sudo:      true
			packages:  "apt"
			lsm:       "apparmor"
			netconfig: "networkmanager"
		}
		ssh: {
			host: "pi.example.com"
		}
	}
}

services: {
	whoami: {
		host: "pi"
		uid:  2001
		// No network: podman's default, its own namespace with the port
		// published on the host's address.
		ports: [8080]
		containers: {
			app: {
				image: "docker.io/traefik/whoami:v1"
				exec:  "--port 8080"
			}
		}
	}
}
