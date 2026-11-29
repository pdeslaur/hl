package homelab

import "github.com/pdeslaur/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: pi01: {platform: schema.#RaspberryPi, ssh: host: "pi01.example.com", services: ["gatus"]}

services: {}
