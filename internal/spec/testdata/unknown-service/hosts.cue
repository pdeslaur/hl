package homelab

import "github.com/pdeslaur/home-infra/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).philde.net"] | [...=~"\\.philde\\.net$"]
}

hosts: rasp01: {platform: schema.#RaspberryPi, ssh: host: "rasp01.philde.net", services: ["gatus"]}

services: {}
