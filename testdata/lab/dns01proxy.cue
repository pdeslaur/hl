package lab

import (
	"list"
	"strings"

	"github.com/pdeslaur/hl/modules/certs/lego"
)

// The ACME DNS-01 proxy: one account per host running lego,
// each holding the bcrypt hash of its derived password.
services: dns01proxy: {
	host:    "pi01"
	uid:     2000
	network: "dmz"
	files: "config.toml": parts: list.Concat([[{text: """
		hostnames = ["dns01proxy.example.com"]
		listen = [":443"]

		"""}], for user in list.SortStrings([for u, _ in _dns01proxyAccounts {u}]) {[
		{text: "\n[[accounts]]\nuser_id = \"\(user)\"\npassword = \""},
		_acme.key & {hmac: user, bcrypt: true},
		{text: "\"\nallow_domains = [\(strings.Join([for d in _dns01proxyAccounts[user] {"\"\(d)\""}], ", "))]\n"},
	]}])
	// Its cache's encryption key, which the key broker derives: a derived
	// secret implies workloadidentity.
	secrets: {
		// From hl's environment, not 1Password.
		API_TOKEN: env: "DNS_API_TOKEN"
		CACHE_KEY: derive: {}
	}
	containers: app: {
		image: "ghcr.io/example/dns01proxy:latest"
		exec:  "run --config /etc/dns01proxy/config.toml"
		secrets: ["API_TOKEN,type=env", "CACHE_KEY,type=env"]
		caps: add: ["NET_BIND_SERVICE"]
		volumes: {
			"/data":                       "data"
			"/etc/dns01proxy/config.toml": "~/.config/config.toml:ro"
		}
	}
}

// An account per lego reaching it, by its user, limited to its domains.
_dns01proxyAccounts: {
	for i in (lego.#Instances & {"hosts": hosts}).out
	if i.dns.generic.env.HTTPREQ_USERNAME != _|_ {
		(i.dns.generic.env.HTTPREQ_USERNAME.text): i.domains
	}
}
