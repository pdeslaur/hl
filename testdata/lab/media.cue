package lab

// A media downloader behind SSO, its client authenticated with its JWT-SVID,
// its traffic held in a VPN container's tunnel: the app is bound to the VPN,
// which waits for its health check. Cloudflare reaches it through a
// locally-managed tunnel, and it sends email, both through cloudflare-sts.
services: media: {
	host: "pi01"
	uid:  2002
	// Forwarded HTTPS from relay, its key generated on pi01.
	wireguard: publicKey: "mQ0Y3S8B1x2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7rs="
	network:  "vpn"
	timeZone: "UTC"
	// It checks the site's API.
	calls: site: {}
	// The exit node may only GET its ping path. No caller has full access,
	// so it sets no port.
	mtls: {
		target: 8000
		callers: exitnode: {port: 9444, get: ["/ping"]}
	}
	// A caller checking the name it dials against the certificate finds it
	// in the SVID.
	spiffe: dnsNames: ["media.example.com"]
	https: {
		port: 8000
		domains: ["media.example.com"]
		// Its forwarder carries TCP alone.
		http3:     false
		timeouts: send: "10m"
		// Through cloudflare-sts. The VPN's DNS lags behind the zone's.
		acme: dns: {
			cloudflareSTS: {}
			resolvers: ["1.1.1.1"]
			propagationDelay:   "2m"
			propagationTimeout: "60m"
		}
		tunnel: id: "00000000-0000-4000-8000-000000000002"
		auth: {
			clientID:        "00000000-0000-0000-0000-000000000001"
			clientAssertion: "spiffe"
			cookieDomain:    "media.example.com"
			touchIcon:       "/img/icon.png"
			bypassPaths: ["/ping", "/api/*"]
			bypassQuery: apikey: "0123456789abcdef"
			bypassHeaders: {
				"X-Client-Token": op: "op://Lab/Secrets/Media/CLIENT_TOKEN"
				"X-Api-Key": op:      "op://Lab/Secrets/Media/API_KEY"
			}
			setHeaders: Authorization: op: "op://Lab/Secrets/Media/AUTHORIZATION"
		}
	}
	files: {
		"settings.json": """
			{"download-dir": "/data/downloads"}

			"""
		// The image runs the executable scripts in /custom-cont-init.d before
		// the app.
		"init/downloads.sh": {
			text: """
				#!/bin/sh
				mkdir -p /data/downloads

				"""
			executable: true
		}
	}
	smtp: {}
	// Talks to its users over Matrix, logging in through the STS in the
	// site's pod.
	matrix: {
		homeserver: "https://matrix.example.com"
		sts: {service: "site", audience: "site-sts"}
		allowedUsers: ["@admin:example.com"]
		inboundURL: "http://127.0.0.1:8000/matrix"
	}
	secrets: WIREGUARD_KEY: op: "op://Lab/Secrets/Media/WIREGUARD_KEY"
	backup: exclude: ["inter", "vpn"]
	apparmor: {
		profile: "media"
		local: """
			/config/ rw,
			/config/** rwk,

			"""
	}
	containers: app: {
		image:      "ghcr.io/example/media:latest"
		entrypoint: "/usr/bin/media"
		exec:       "--config /config"
		caps: add: ["SETUID", "SETGID"]
		mounts: ["type=tmpfs,destination=/run,chown=true"]
		volumes: {
			"/config":               "config"
			"/data":                 "/mnt/nas/media"
			"/inter":                "inter"
			"/config/settings.json": "~/.config/settings.json"
			"/custom-cont-init.d":   "~/.config/init:ro"
		}
		requires: ["vpn"]
		bindsTo: ["vpn"]
		after: ["vpn"]
		// Waits on its peers' goodbyes before exiting.
		stopTimeout: 20
	}
	containers: vpn: {
		image:           "ghcr.io/example/vpn:latest"
		user:            ""
		group:           ""
		noNewPrivileges: false
		relabel:         false
		caps: {
			drop: []
			add: ["NET_ADMIN", "NET_RAW"]
		}
		devices: ["/dev/net/tun"]
		secrets: ["WIREGUARD_KEY,type=env"]
		volumes: "/state": "vpn"
		health: {
			cmd:         "/healthcheck"
			interval:    "5s"
			timeout:     "5s"
			startPeriod: "10s"
			retries:     3
		}
		notify: "healthy"
		upholds: ["app"]
		startTimeout: "5min"
	}
}
