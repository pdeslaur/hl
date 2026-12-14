package homelab

import "github.com/pdeslaur/hl/modules/time/chrony"

// Importing a package no file at the top imports.
hosts: pi01: modules: time: chrony.#Chrony & {servers: ["time.example.com"]}

services: dns: {
	module: "service"
	host:   "pi01"
	uid:    2002
	containers: dns: image: "docker.io/library/coredns:1"
}

// Read by a service in another subdirectory.
_dnsPort: 53
