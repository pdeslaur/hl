package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

// Debian leaves what configures the network to the host, which names none.
hosts: pi01: {platform: schema.#Debian & {arch: "arm64"}, ssh: host: "pi01.example.com"}
