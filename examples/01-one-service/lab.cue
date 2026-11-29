package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

// The lab's hosts, networks and services, with hl's fleet-wide checks.
hl.#Lab

hosts: pi: {
	// Raspberry Pi OS: Debian, its network managed by NetworkManager.
	platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
	ssh: host: "pi.example.com"
}

services: whoami: {
	host: "pi"
	uid:  2001
	// No network: podman's default, its own namespace with the port published
	// on the host's address.
	ports: [8080]
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}
