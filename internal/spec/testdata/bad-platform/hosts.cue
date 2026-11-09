package homelab

import "github.com/pdeslaur/home-infra/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).philde.net"] | [...=~"\\.philde\\.net$"]
}

hosts: kvm01: {platform: {arch: "arm", stateDir: "/userdata/hl", init: "openrc"}, ssh: host: "kvm01.philde.net"}

services: {}
