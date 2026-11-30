package lab

// Hosts running lego get certificates through dns01proxy, lego's httpreq
// provider with an account per host. Each one's password is HMAC(key, its
// user). The router's resolver doesn't return the challenge record, so lego
// checks propagation through Cloudflare's.
_acme: {
	email: "admin@example.com"
	key: op: "op://Lab/Secrets/DNS01_PROXY_KEY"
}

// #dns01proxy is a host's way to dns01proxy, as its user.
#dns01proxy: {
	user: string
	dns: {
		generic: {
			provider: "httpreq"
			env: {
				HTTPREQ_ENDPOINT: text: "https://dns01proxy.example.com"
				HTTPREQ_USERNAME: text: user
				HTTPREQ_PASSWORD: _acme.key & {hmac: user}
			}
		}
		resolvers: ["1.1.1.1:53"]
	}
}

_legoARMv7: {
	url:     "https://example.com/lego_linux_armv7.tar.gz"
	sha256:  "1111111111111111111111111111111111111111111111111111111111111111"
	extract: "lego"
}

_legoARM64: {
	url:     "https://example.com/lego_linux_arm64.tar.gz"
	sha256:  "2222222222222222222222222222222222222222222222222222222222222222"
	extract: "lego"
}
