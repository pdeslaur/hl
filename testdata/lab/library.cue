package lab

// A media library behind a sidecar signing its users in: SSO covers the
// sidecar's account pages alone, since the library's apps can't sign in
// through a browser and carry the sidecar's tokens instead. The sidecar
// reads who signed in from a header, which only Caddy sets. Cloudflare
// reaches it through a locally-managed tunnel, its credentials from
// cloudflare-sts.
services: library: {
	host:    "pi02"
	uid:     2005
	network: "dmz"
	edge: cloudflared: id: "00000000-0000-4000-8000-000000000002"
	https: {
		port: 8097
		domains: ["library.example.com"]
		// Its apps read ahead, then stop reading for a while.
		timeouts: send: "5m"
		// Caddy's own CA, which its apps trust.
		caddy: acme: internal: {}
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
		volumes: {
			"/config": "config"
			// The books, from the media share, which the app only reads.
			"/books": nfs: {share: "media", path: "books", ro: true}
		}
	}
	// The media service approves sign-ins on the accounts sidecar's socket,
	// which the app, not mounting its volume, can't reach.
	mtls: callers: media: {port: 9446, socket: {volume: "internal", path: "accounts.sock"}}
	backup: exclude: ["internal"]
	containers: accounts: {
		image: "ghcr.io/example/library-accounts:latest"
		env: {
			LIBRARY_DB:    "/config/library.db"
			INTERNAL_ADDR: "unix:/run/internal/accounts.sock"
		}
		volumes: {
			"/config":       "config"
			"/run/internal": "internal"
		}
		requires: ["app"]
		after: ["app"]
	}
}
