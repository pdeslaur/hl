package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/jetkvm"
	"github.com/pdeslaur/hl/modules/lego"
)

// A JetKVM attached to pi03, with a certificate for its UI. It runs no
// services and has no systemd or package manager: lego ships in the bundle.
hosts: kvm: {
	platform: schema.#JetKVM
	ssh: {host: "kvm.home.arpa", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			// GAP(03.3): the certificate's domains are lego's, not the host's.
			domains: ["kvm.example.com"]
			email: "admin@example.com"
			// GAP(05.2): dns01proxy's URL and this host's account come from
			// the lab's dns01proxy, which gets an account per host running lego.
			release: {
				url:     "https://github.com/go-acme/lego/releases/download/v4.28.1/lego_v4.28.1_linux_armv7.tar.gz"
				sha256:  "1111111111111111111111111111111111111111111111111111111111111111"
				extract: "lego"
			}
			deployHook: modules.tls.hook
		}
		tls:       jetkvm.#TLS
		blockHTTP: jetkvm.#BlockHTTP
	}
}

// Hosts' own certificates, for UIs outside any service, through a DNS-01
// proxy holding the zone's token: each host gets an account for its own
// domains alone.
// GAP(05.2): accounts from every host running lego.
services: dns01proxy: {
	host:    "pi01"
	uid:     2000
	network: "dmz"
	secrets: {
		API_TOKEN: op: "op://Lab/Cloudflare/dns-token"
		CACHE_KEY: derive: {}
	}
	containers: app: {
		image: "ghcr.io/example/dns01proxy:1"
		secrets: ["API_TOKEN,type=env", "CACHE_KEY,type=env"]
		caps: add: ["NET_BIND_SERVICE"]
		volumes: "/data": "data"
	}
}
