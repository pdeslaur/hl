package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	agent: trustBundleURL: "https://oidc.example.com/bundle"
}

for h in ["a", "b"] {
	hosts: (h): {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "\(h).example.com"}
}

