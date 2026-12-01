package lab

import (
	"list"
	"strings"

	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/devices/jetkvm"
	"github.com/pdeslaur/hl/modules/certs/lego"
)

// A JetKVM attached to srv01, with a certificate for its UI. It runs no
// services and has no systemd, package manager or SPIRE agent: lego ships in
// the bundle, and reaches the DNS-01 proxy below with a password of its own.
hosts: kvm: {
	platform: schema.#JetKVM
	ssh: {host: "kvm.example.com", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			domains: ["kvm.example.com"]
			email: "admin@example.com"
			dns: generic: {
				provider: "httpreq"
				env: {
					HTTPREQ_ENDPOINT: text: "https://dns01.example.com"
					HTTPREQ_USERNAME: text: "kvm"
					HTTPREQ_PASSWORD: _dns01Key & {hmac: "kvm"}
				}
			}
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

// Each host's password for the proxy is HMAC(key, its name).
_dns01Key: op: "op://Lab/DNS01Proxy/key"

// The DNS-01 proxy holds the zone's token, so hosts without an identity don't:
// an account per host whose lego uses it, limited to that host's domains.
_dns01Accounts: {
	for i in (hl.#LegoInstances & {"hosts": hosts}).out
	if i.dns.generic.env.HTTPREQ_USERNAME != _|_ {
		(i.dns.generic.env.HTTPREQ_USERNAME.text): i.domains
	}
}

services: dns01proxy: {
	host:    "srv01"
	uid:     2008
	network: "infra"
	files: "config.toml": parts: list.Concat([[{text: """
		hostnames = ["dns01.example.com"]
		listen = [":8443"]

		"""}], for user in list.SortStrings([for u, _ in _dns01Accounts {u}]) {[
		{text: "\n[[accounts]]\nuser_id = \"\(user)\"\npassword = \""},
		_dns01Key & {hmac: user, bcrypt: true},
		{text: "\"\nallow_domains = [\(strings.Join([for d in _dns01Accounts[user] {"\"\(d)\""}], ", "))]\n"},
	]}])
	secrets: {
		API_TOKEN: op: "op://Lab/Cloudflare/dns-token"
		CACHE_KEY: derive: {}
	}
	containers: app: {
		image: "ghcr.io/example/dns01proxy:1"
		exec:  "run --config /etc/dns01proxy/config.toml"
		secrets: ["API_TOKEN,type=env", "CACHE_KEY,type=env"]
		volumes: {
			"/data":                       "data"
			"/etc/dns01proxy/config.toml": "~/.config/config.toml:ro"
		}
	}
}
