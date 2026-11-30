package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [string]: schema.#Host

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

// gatus calls radarr, which doesn't list it among its callers.
services: gatus: {module: "service", host: "pi01", uid: 2000, mtls: calls: radarr: {}}
services: radarr: {module: "service", host: "pi01", uid: 2001, mtls: callers: {}}
