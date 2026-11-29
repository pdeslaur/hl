package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: pi01: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "pi01.example.com"
	// A shim on a VLAN, which the link carries tagged.
	shims: ["dmz"]
}

networks: dmz: macvlan: vlan: 10
