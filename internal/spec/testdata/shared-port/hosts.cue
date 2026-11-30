package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: [string]: schema.#Host

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

services: whoami: {module: "service", host: "pi01", uid: 2000, ports: [8080]}
services: echo: {module: "service", host: "pi01", uid: 2001, ports: [9090, 8080]}
