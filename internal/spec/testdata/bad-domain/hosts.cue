package homelab

import "github.com/pdeslaur/home-infra/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {platform: schema.#JetKVM, ssh: host: "console.example.com", cert: domains: ["console.example.org"]}

services: {}
