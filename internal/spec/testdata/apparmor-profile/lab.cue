package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

services: gatus: {
	host: "pi01"
	uid:  2000
	containers: app: image: "x.io/gatus"
	apparmor: {profile: "..", local: "/config/ rw,\n"}
}
