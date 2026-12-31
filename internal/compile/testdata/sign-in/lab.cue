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
	agent: {trustBundleURL: "https://oidc.example.com/bundle", sha256: arm64: "0000000000000000000000000000000000000000000000000000000000000000"}
}

services: [string]: workloadidentity?: spire: {}
services: "spire-server": {host: "pi01", uid: 2001}

networks: lan: macvlan: {}

services: gatus: {
	host:    "pi01"
	uid:     2000
	network: "lan"
}

sso: {issuer: "https://id.example.com", kind: "pocketid"}
hlet: {dashboard: "gatus", adminClaims: groups: "lab admins"}
services: gatus: https: {
	port: 8080
	domains: ["gatus.example.com"]
	caddy: acme: dns: cloudflare: token: op: "op://Lab/Secrets/CLOUDFLARE_DNS_TOKEN"
	auth: {clientID: "00000000-0000-4000-8000-000000000007", clientAssertion: "spiffe"}
}
