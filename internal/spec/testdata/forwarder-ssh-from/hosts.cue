package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
)

hl.#Lab

hosts: relay: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: host: "relay.example.com"
	modules: "forwarder": wireguard.#Forwarder & {
		address: {ipv4: "10.99.0.1", ipv6: "fd99::1"}
		ports: tcp: {}
		sshFrom: ["10.20.0.0/24", "10.20.0.0/33"]
	}
}
