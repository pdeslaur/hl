package homelab

import "github.com/pdeslaur/home-infra/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).philde.net"] | [...=~"\\.philde\\.net$"]
}

hosts: kvm01: {platform: schema.#JetKVM, ssh: host: "kvm01.philde.net", cert: domains: ["kvm01.example.com"]}

services: {}
