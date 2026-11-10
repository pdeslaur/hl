package homelab

import "github.com/pdeslaur/home-infra/hl/schema"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: rasp01: {platform: schema.#RaspberryPi, ssh: host: "rasp01.example.com", services: ["gatus"]}

services: {}
