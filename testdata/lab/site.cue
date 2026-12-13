@extern(embed)

package lab

// A static site with several domains, an API on another port that a one-shot
// container migrates first and that reloads the keys another container writes
// at each start, and a tunnel whose credentials join two secrets. The API
// signs users in through the issuer itself, its client authenticated by the
// OIDC relay.
// The exit node calls the API over mTLS, the media service only a GET of its
// health and version paths, and Cloudflare reaches the site through its own tunnel.
// Its backups are copied offsite.
services: site: {
	host:    "pi01"
	uid:     2001
	network: "lan"
	backup: exclude: ["keys"]
	backup: restic: offsite: {
		bucket:   "example-backups"
		audience: "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/home/providers/spire"
	}
	mtls: {
		port:   9443
		target: 9000
		callers: {
			exitnode: {}
			media: {port: 9444, get: ["/healthz", "/api/version"]}
			// pi01's journal-upload, a unit of the host's own, posts events: their
			// source is the query hl sets, whatever the uploader sends.
			pi01: {
				host: {name: "pi01", unit: "journal-upload"}
				port: 9445
				requests: [{method: "POST", path: "/api/events/*"}]
				query: source: "pi01"
				dropHeaders: ["X-Source*"]
			}
			// pi02's reach a listener of the app's for it alone.
			pi02: {
				host: {name: "pi02", unit: "journal-upload"}
				port:   9446
				target: 9001
				requests: [{method: "POST", path: "/api/events/*"}]
				query: source: "pi02"
			}
			// relay's, under a name of the call's own.
			"relay-journal": {
				host: {name: "relay", unit: "journal-upload"}
				port: 9447
				requests: [{method: "POST", path: "/api/events/*"}]
				query: source: "relay"
			}
			// notes posts on the same listener, limited alike: the sidecar is
			// mtls-9447.
			notes: {
				port: 9447
				requests: [{method: "POST", path: "/api/events/*"}]
				query: source: "relay"
			}
		}
	}
	// journal-upload checks the name it dials against the certificate.
	workloadidentity: dnsNames: ["www.example.org"]
	edge: cloudflared: token: op: "op://Lab/Secrets/Site/CLOUDFLARE_TUNNEL_TOKEN"
	https: {
		port: 8080
		domains: ["www.example.org", "example.org"]
		routes: [{port: 9000, paths: ["/api/*", "/healthz"]}]
		// Cloudflare's API through the plugin's own options: one token
		// editing the zone's DNS, another only reading its zones.
		caddy: acme: {
			email: "admin@example.org"
			dns: generic: {
				provider: "cloudflare"
				env: {
					CF_DNS_TOKEN: op:  "op://Lab/Secrets/Site/CLOUDFLARE_DNS_TOKEN"
					CF_ZONE_TOKEN: op: "op://Lab/Secrets/Site/CLOUDFLARE_ZONE_TOKEN"
				}
				options: {
					api_token:  "{env.CF_DNS_TOKEN}"
					zone_token: "{env.CF_ZONE_TOKEN}"
				}
			}
		}
	}
	files: {
		"Caddyfile": _ @embed(file=site/Caddyfile, type=text)
		// Served from disk: a new page needs no restart. The directory is
		// mounted, as hl replaces the file.
		"www/index.html": {
			text:    _ @embed(file=site/index.html, type=text)
			restart: false
		}
		"www/style.css": {
			text:    _ @embed(file=site/style.css, type=text)
			restart: false
		}
		"api.env": parts: [{text: "API_TOKEN="}, {env: "SITE_API_TOKEN"}, {text: "\n"}]
	}
	secrets: {
		TUNNEL_ID: op:     "op://Lab/Secrets/Site/TUNNEL_ID"
		TUNNEL_SECRET: op: "op://Lab/Secrets/Site/TUNNEL_SECRET"
		TUNNEL_CREDENTIALS: parts: [TUNNEL_ID, {text: ":"}, TUNNEL_SECRET]
	}
	containers: web: {
		image: "docker.io/library/caddy:alpine"
		exec:  "caddy run --config /etc/caddy/Caddyfile"
		volumes: {
			"/etc/caddy/Caddyfile": "~/.config/Caddyfile:ro"
			"/srv":                 "~/.config/www:ro"
		}
	}
	containers: api: {
		image:      "ghcr.io/example/api:1.2"
		autoUpdate: "off"
		env: {
			LISTEN:             "127.0.0.1:9000"
			BANNER:             "Welcome home"
			KEYS_FILE:          "/etc/keys/keys.json"
			OIDC_DISCOVERY_URL: "http://127.0.0.1:8095/.well-known/openid-configuration"
		}
		volumes: {
			"/etc/api.env": "~/.config/api.env:ro"
			"/etc/keys":    "keys:ro"
		}
		requires: ["migrate"]
		after: ["migrate", "keys"]
		reloadSignal: "SIGHUP"
	}
	// Writes the keys the API trusts, generated each time it starts and signed
	// with the service's SVID, and has the API read them again.
	containers: keys: {
		image: "ghcr.io/example/keys:1.0"
		env: KEYS_FILE:       "/run/keys/keys.json"
		volumes: "/run/keys": "keys"
		notify: "true"
		reloads: ["api"]
		workloadAPI: true
	}
	containers: migrate: {
		image:   "ghcr.io/example/api:1.2"
		exec:    "migrate --to=latest"
		oneshot: true
		volumes: "/etc/api.env": "~/.config/api.env:ro"
	}
	containers: tunnel: {
		image:      "localhost.example/tunnel:latest"
		autoUpdate: "local"
		secrets: ["TUNNEL_CREDENTIALS,type=env,target=CREDENTIALS"]
	}
}

// Secrets the key broker derives: one alone, one renamed keeping its key, and
// one inside parts.
services: site: {
	secrets: {
		SESSION_KEY: derive: {}
		PEPPER: derive: name: "OLD_PEPPER"
		DB_PASSWORD: derive: {bytes: 24, encoding: "base64"}
		DATABASE_URL: parts: [{text: "postgres://site:"}, DB_PASSWORD, {text: "@127.0.0.1:5432/site"}]
	}
	containers: api: secrets: [
		"SESSION_KEY,type=env",
		"PEPPER,type=env,target=API_PEPPER",
		"DATABASE_URL,type=env",
	]
	containers: migrate: secrets: ["DATABASE_URL,type=env"]
}
