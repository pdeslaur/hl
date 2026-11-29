package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {platform: schema.#JetKVM, ssh: host: "console.example.com"}

services: gatus: {module: "service", host: "console", uid: 2000}
