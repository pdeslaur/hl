package lab

import (
	"list"
	"strings"
)

// The ACME DNS-01 proxy: one account per service with https and per host,
// each holding the bcrypt hash of its derived password.
services: dns01proxy: {
	uid:     2000
	network: "dmz"
	files: "config.toml": parts: list.Concat([[{text: """
		hostnames = ["dns01proxy.example.com"]
		listen = [":443"]

		"""}], for user in list.SortStrings([for u, _ in _dns01proxyAccounts {u}]) {[
		{text: "\n[[accounts]]\nuser_id = \"\(user)\"\npassword = \""},
		_acme.dns01proxy.key & {hmac: user, bcrypt: true},
		{text: "\"\nallow_domains = [\(strings.Join([for d in _dns01proxyAccounts[user] {"\"\(d)\""}], ", "))]\n"},
	]}])
	// Its cache's encryption key, which the key broker derives: a derived
	// secret implies spiffe.
	secrets: {
		API_TOKEN: op: "DNS_API_TOKEN"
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

_dns01proxyAccounts: {
	for name, s in services if s.https != _|_ {(name): s.https.domains}
	for name, h in hosts if h.modules.lego != _|_ {(name): h.cert.domains}
}
