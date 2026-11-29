package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {platform: {arch: "arm", stateDir: "/userdata/hl", init: "openrc"}, ssh: host: "console.example.com"}
