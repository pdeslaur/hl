package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

networks: apps: macvlan: vlan: 60

identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	agent: trustBundleURL: "https://oidc.example.com/bundle"
}

services: "spire-server": {host: "pi01", uid: 2009}

// pi01 runs no journal-upload: no host module registers it.
services: logs: {
	host:    "pi01"
	uid:     2000
	network: "apps"
	mtls: {
		ghostunnel: {}
		port:   9443
		target: 9428
		callers: pi01: host: {name: "pi01", unit: "journal-upload"}
	}
}
