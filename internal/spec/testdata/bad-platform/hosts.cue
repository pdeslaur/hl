package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [string]: schema.#Host

hosts: console: {platform: {arch: "arm", stateDir: "/userdata/hl", init: "openrc"}, ssh: host: "console.example.com"}
