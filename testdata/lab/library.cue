package lab

// A media library behind a sidecar signing its users in: SSO covers the
// sidecar's account pages alone, since the library's apps can't sign in
// through a browser and carry the sidecar's tokens instead. The sidecar
// reads who signed in from a header, which only Caddy sets.
services: library: {
	host:    "pi02"
	uid:     2005
	network: "dmz"
	https: {
		port: 8097
		domains: ["library.example.com"]
		// Its apps read ahead, then stop reading for a while.
		caddy: writeIdle: "5m"
		// Caddy's own CA, which its apps trust.
		acme: internal: {}
		auth: {
			clientID:        "00000000-0000-0000-0000-000000000005"
			clientAssertion: "spiffe"
			paths: ["/account/*"]
			forwardClaims: preferred_username: "X-Library-User"
			logoutPath: "/account/logout"
		}
	}
	containers: app: {
		image: "ghcr.io/example/library:latest"
		volumes: "/config": "config"
	}
	containers: accounts: {
		image: "ghcr.io/example/library-accounts:latest"
		env: LIBRARY_DB:    "/config/library.db"
		volumes: "/config": "config"
		requires: ["app"]
		after: ["app"]
	}
}
