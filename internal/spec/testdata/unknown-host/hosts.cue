package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

services: gatus: {module: "service", host: "pi09", uid: 2000}
