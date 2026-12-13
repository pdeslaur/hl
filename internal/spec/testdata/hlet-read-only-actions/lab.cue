package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	agent: trustBundleURL: "https://oidc.example.com/bundle"
}

services: "spire-server": {host: "pi01", uid: 2001}

services: gatus: {
	host: "pi01"
	uid:  2000
	containers: app: image: "x.io/gatus"
}

hlet: {dashboard: "gatus", readOnly: ["pi01"]}
services: "spire-server": hlet: actions: ["restart"]
