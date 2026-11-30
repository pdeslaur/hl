package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/certs/lego"
)

hl.#Lab

hosts: [Name=string]: schema.#Host & {
	modules: lego?: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {
	platform: schema.#JetKVM
	ssh: host: "console.example.com"
	modules: "lego": lego.#Lego & {
		domains: ["console.example.org"]
		email:   "admin@example.com"
		dns01proxy: {url: "https://dns01proxy.example.com", user: "console", key: env: "DNS01_PROXY_KEY"}
		release: {url: "https://example.com/lego.tar.gz", sha256: "0000000000000000000000000000000000000000000000000000000000000000"}
	}
}
