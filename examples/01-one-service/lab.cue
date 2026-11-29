package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

// GAP(01.1): hl.#Lab declares hosts, networks and services, and holds the
// fleet-wide checks a spec copies into checks.cue today.
hl.#Lab

// The home network, untagged on the host's link.
networks: lan: {}

hosts: pi: {
	platform: schema.#RaspberryPi
	ssh: host: "pi.home.arpa"
	// GAP(01.3): no modules. netns, which the service's network units need,
	// comes from the services placed here.
}

services: whoami: {
	// GAP(01.2): the service names its host, rather than the host listing it.
	host:    "pi"
	uid:     2001
	network: "lan"
	// GAP(01.4): no backup block.
	// GAP(01.5): or `network: "host"` with `ports: [8080]`, publishing on the
	// host's address instead of a macvlan of its own.
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}
