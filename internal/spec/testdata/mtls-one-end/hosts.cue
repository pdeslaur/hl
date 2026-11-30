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

// radarr lets gatus call it, but gatus doesn't declare the call.
services: gatus: {module: "service", host: "pi01", uid: 2000, mtls: calls: {}}
services: radarr: {module: "service", host: "pi01", uid: 2001, mtls: {target: 7878, callers: gatus: id: "spiffe://example.com/svc/gatus"}}
