package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

networks: apps: macvlan: vlan: 60

identity: {
	trustDomain: "lab.example.com"
	domain:      "example.com"
	version:     "1.16.0"
	agent: trustBundleURL: "https://oidc.example.com/bundle"
}

services: "spire-server": {host: "pi01", uid: 2009}

services: [string]: {host: "pi01", mtls?: ghostunnel: {}}

// gatus calls three services: one by its own DNS name, one on podman's
// default network, through its host, and one with its address set.
services: gatus: {
	uid:     2000
	network: "apps"
	mtls: calls: {
		radarr: {}
		sonarr: {}
		lidarr: address: "lidarr.internal:9443"
	}
}

// radarr is at media.example.com, and gives gatus a listener of its own.
services: radarr: {
	uid:     2001
	network: "apps"
	mtls: {
		dnsName: "media.example.com"
		port:    9443
		target:  7878
		callers: gatus: {port: 9444, target: 7879, get: ["/api"]}
	}
	https: {port: 7878, domains: ["media.example.com"], caddy: acme: {email: "a@example.com", dns: cloudflare: token: op: "op://a/b/c"}}
}

// sonarr publishes its listener on the host's address.
services: sonarr: {
	uid: 2002
	ports: [9443]
	mtls: {port: 9443, target: 8989, callers: gatus: {}}
}

services: lidarr: {
	uid:     2003
	network: "apps"
	mtls: {port: 9443, target: 8686, callers: gatus: {}}
}
