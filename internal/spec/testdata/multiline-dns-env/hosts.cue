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
		email: "admin@example.com"
		dns: generic: {
			provider: "httpreq"
			env: HTTPREQ_USERNAME: text: "console\nHTTPS_PROXY=http://proxy.example.com"
		}
		release: {url: "https://example.com/lego.tar.gz", sha256: "0000000000000000000000000000000000000000000000000000000000000000"}
	}
}
