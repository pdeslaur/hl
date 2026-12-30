package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/certs/lego"
)

hl.#Lab

hosts: console: {
	platform: schema.#JetKVM
	ssh: host: "console.example.com"
	modules: "lego": lego.#Lego & {
		domains: ["console.example.com"]
		email: "a;id@example.com"
		dns: cloudflare: token: env: "CLOUDFLARE_TOKEN"
		release: {url: "https://example.com/lego.tar.gz", sha256: "0000000000000000000000000000000000000000000000000000000000000000"}
	}
}
