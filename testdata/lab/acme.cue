package lab

// Hosts running lego get certificates through dns01proxy. Each one's password
// is HMAC(key, its user).
_acme: {
	email: "admin@example.com"
	dns01proxy: {
		url: "https://dns01proxy.example.com"
		key: op: "op://Lab/Secrets/DNS01_PROXY_KEY"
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
