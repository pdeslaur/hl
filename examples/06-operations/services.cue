@extern(embed)

package lab

services: [string]: {
	host:     *"pi" | string
	timeZone: "America/New_York"
	// SPIRE gives services their identities; ghostunnel carries their mTLS.
	workloadidentity?: spire: {}
	mtls?: ghostunnel: {}
	backup: restic: {
		repository: nfs: share: "backups"
		password: op: "op://Lab/Restic/password"
		// Copied daily to the service's folder of a bucket, as
		// spiffe://<trust domain>/backup/<name>.
		offsite: {
			bucket:   "lab-backups"
			audience: "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/lab/providers/spire"
		}
	}
	// The broker the Caddy and cloudflared sidecars act through, as the
	// service's SPIFFE ID: no Cloudflare token in their pods.
	cloudflareSTS: url: "https://sts.example.com"
	https?: caddy: acme: {
		email: "admin@example.com"
		dns: cloudflareSTS: {}
	}
}

services: whoami: {
	uid: 2001
	mesh: {
		port: 8080
		tailscale: authKey: op: "op://Lab/Tailscale/auth-key"
	}
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}

services: vaultwarden: {
	host:    "srv01"
	uid:     2002
	network: "lan"
	https: {
		port: 8080
		domains: ["vault.example.com"]
	}
	secrets: ADMIN_TOKEN: op: "op://Lab/Vaultwarden/admin-token"
	containers: app: {
		image: "docker.io/vaultwarden/server:1"
		env: {
			ROCKET_ADDRESS:  "127.0.0.1"
			ROCKET_PORT:     "8080"
			DOMAIN:          "https://vault.example.com"
			SIGNUPS_ALLOWED: "false"
		}
		secrets: ["ADMIN_TOKEN,type=env"]
		volumes: "/data": "data"
	}
}

services: jellyfin: {
	host:    "srv01"
	uid:     2003
	network: "dmz"
	https: {
		port: 8096
		domains: ["media.example.com"]
		timeouts: send: "5m"
	}
	mtls: {
		target: 8096
		// Homepage gets a listener of its own, passing a bodiless GET of these
		// paths alone.
		callers: homepage: {port: 9444, get: ["/System/Info/Public", "/Sessions"]}
	}
	backup: exclude: ["cache"]
	containers: app: {
		image: "docker.io/jellyfin/jellyfin:10"
		volumes: {
			"/config": "config"
			"/cache":  "cache"
			"/media": nfs: {share: "media", ro: true}
		}
	}
}

// The service identity.server.service names: hl fills in its containers, the
// server, its entries reconciler and the key broker.
services: "spire-server": {
	host:    "srv02"
	uid:     2010
	network: "identity"
}

// The issuer is the lab's own service; hl only needs its URL.
services: pocketid: {
	host:    "srv01"
	uid:     2011
	network: "infra"
	https: {
		port: 1411
		domains: ["id.example.com"]
	}
	secrets: ENCRYPTION_KEY: derive: {}
	containers: app: {
		image: "ghcr.io/pocket-id/pocket-id:v1"
		env: {
			APP_URL:     "https://id.example.com"
			TRUST_PROXY: "true"
			PORT:        "1411"
			HOST:        "127.0.0.1"
		}
		secrets: ["ENCRYPTION_KEY,type=env"]
		volumes: "/app/data": "data"
	}
}

services: homepage: {
	uid:     2004
	network: "apps"
	https: {
		port: 3000
		domains: ["home.example.com"]
		auth: {
			clientID:        "00000000-0000-4000-8000-000000000004"
			clientAssertion: "spiffe"
		}
	}
	// A ghostunnel client on 127.0.0.1:9444, the port Jellyfin gives Homepage,
	// dialing jellyfin.example.com and checking Jellyfin's SPIFFE ID.
	mtls: calls: jellyfin: {}
	files: {
		"services.yaml": _ @embed(file=homepage/services.yaml, type=text)
	}
	containers: app: {
		image: "ghcr.io/gethomepage/homepage:v1"
		env: {
			HOMEPAGE_ALLOWED_HOSTS: "home.example.com"
			PORT:                   "3000"
		}
		volumes: "/app/config/services.yaml": "~/.config/services.yaml:ro"
	}
}

services: paperless: {
	host:    "srv01"
	uid:     2005
	network: "apps"
	https: {
		port: 8000
		domains: ["docs.example.com"]
		auth: {
			clientID:        "00000000-0000-4000-8000-000000000005"
			clientAssertion: "spiffe"
			forwardClaims: preferred_username: "X-Remote-User"
		}
	}
	// Derived by the key broker from Paperless's SPIFFE ID: stored nowhere,
	// the same on any host.
	secrets: {
		SECRET_KEY: derive: {}
		DB_PASSWORD: derive: {bytes: 24, encoding: "base64"}
	}
	containers: app: {
		image: "ghcr.io/paperless-ngx/paperless-ngx:2"
		user:  "1000"
		env: {
			PAPERLESS_URL:                          "https://docs.example.com"
			PAPERLESS_BIND_ADDR:                    "127.0.0.1"
			PAPERLESS_DBHOST:                       "127.0.0.1"
			PAPERLESS_ENABLE_HTTP_REMOTE_USER:      "true"
			PAPERLESS_HTTP_REMOTE_USER_HEADER_NAME: "HTTP_X_REMOTE_USER"
		}
		secrets: [
			"SECRET_KEY,type=env,target=PAPERLESS_SECRET_KEY",
			"DB_PASSWORD,type=env,target=PAPERLESS_DBPASS",
		]
		volumes: {
			"/usr/src/paperless/data":  "data"
			"/usr/src/paperless/media": "media"
		}
		requires: ["db"]
		after: ["db"]
	}
	containers: db: {
		image: "docker.io/library/postgres:17"
		user:  "999"
		env: {
			POSTGRES_DB:   "paperless"
			POSTGRES_USER: "paperless"
		}
		secrets: ["DB_PASSWORD,type=env,target=POSTGRES_PASSWORD"]
		volumes: "/var/lib/postgresql/data": "db"
	}
}
