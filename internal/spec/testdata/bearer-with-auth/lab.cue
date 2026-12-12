package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

networks: apps: macvlan: vlan: 60

sso: {issuer: "https://id.example.com", kind: "pocketid"}

services: gatus: {
	host:    "pi01"
	uid:     2000
	network: "apps"
	https: {
		port: 8080
		domains: ["status.example.com"]
		caddy: acme: {email: "a@example.com", dns: cloudflare: token: op: "op://a/b/c"}
		// Two ways to authenticate on one proxy.
		auth: {clientID: "gatus", clientAssertion: "spiffe"}
		bearer: {resource: "https://status.example.com", clientIDs: ["agent"]}
	}
}
