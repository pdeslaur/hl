@extern(embed)

package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/chrony"
	"github.com/pdeslaur/hl/modules/nfs"
	"github.com/pdeslaur/hl/modules/sshd"
)

hl.#Lab

networks: {
	dmz: vlan:      10
	identity: vlan: 30
	infra: vlan:    40
	apps: vlan:     60
}

// GAP(04.1): SPIRE as one block: the server's service, an agent on every
// host, registration entries, the key broker, and each service's identity.
identity: hl.#SPIRE & {
	trustDomain: "lab.example.com"
	// Services' DNS names, which mTLS callers dial.
	domain: "home.arpa"
	server: {
		// GAP(04.5): the service hl renders for the server.
		service: "spire-server"
		release: {
			url:    "https://github.com/spiffe/spire/releases/download/v1.14.0/spire-1.14.0-linux-arm64-musl.tar.gz"
			sha256: "0000000000000000000000000000000000000000000000000000000000000000"
		}
	}
	// GAP(04.2): each host's DevID from spire/devid/<host>.*, as
	// `hl host devid` writes it.
}

// GAP(04.4): SSO through one issuer, for every service's https.auth.
sso: hl.#PocketID & {
	service: "pocketid"
	issuer:  "https://id.example.com"
}

hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
	nas: nfs.#NFS & {
		server: "nas.home.arpa"
		mounts: "/mnt/nas/backups": {description: "NAS backups share", export: "/export/backups"}
	}
}

hosts: pi01: {
	platform: schema.#RaspberryPi
	ssh: host: "pi01.home.arpa"
	modules: nas: mounts: "/mnt/nas/media": {
		description: "NAS media share"
		export:      "/export/media"
		options:     "ro,hard,_netdev"
	}
}

hosts: pi02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "pi02.home.arpa"
	link: "end0"
	modules: nas: tmpfs: "/mnt"
}

// The identity host runs the SPIRE server alone.
hosts: pi03: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "pi03.home.arpa"
	link: "end0"
	modules: nas: tmpfs: "/mnt"
}

services: [string]: {
	timeZone: "America/New_York"
	backup: {
		repository: "/mnt/nas/backups/services"
		password: op: "op://Lab/Restic/password"
	}
	// GAP(05.3): certificates through cloudflare-sts, as the service's SPIFFE
	// ID, rather than a DNS token every host holds.
	https?: acme: {
		email: "admin@example.com"
		dns: cloudflareSTS: {}
	}
	// Offsite copies of every repository, as spiffe://<trust domain>/backup/<name>.
	backup: offsite: {
		bucket:   "lab-backups"
		audience: "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/lab/providers/spire"
	}
	// GAP(04.1): no keybroker or cloudflareSTS blocks; identity provides them.
}

// GAP(05.3): the broker the services' Caddy, cloudflared and SMTP sidecars act
// through, named once.
cloudflareSTS: url: "https://sts.example.com"

services: "spire-server": {
	host:    "pi03"
	uid:     2010
	network: "identity"
	// GAP(04.5): containers, entries and the key broker rendered by identity.
}

services: pocketid: {
	host:    "pi02"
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
	host:    "pi02"
	uid:     2004
	network: "apps"
	https: {
		port: 3000
		domains: ["home.example.com"]
		// GAP(04.4): the issuer comes from sso.
		auth: {
			clientID:        "00000000-0000-4000-8000-000000000004"
			clientAssertion: "spiffe"
		}
	}
	// GAP(04.3): hl derives the local port, address and SPIFFE ID from
	// jellyfin's mtls.
	calls: jellyfin: {}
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

services: jellyfin: {
	host:    "pi01"
	uid:     2003
	network: "dmz"
	https: {
		port: 8096
		domains: ["media.example.com"]
	}
	mtls: {
		port:   9443
		target: 8096
		callers: homepage: {port: 9444, get: ["/System/Info/Public", "/Sessions"]}
	}
	noBackup: ["cache"]
	containers: app: {
		image: "docker.io/jellyfin/jellyfin:10"
		volumes: {
			"/config": "config"
			"/cache":  "cache"
			"/media":  "/mnt/nas/media:ro"
		}
	}
}

services: paperless: {
	host:    "pi02"
	uid:     2005
	network: "apps"
	https: {
		port: 8000
		domains: ["docs.example.com"]
		auth: {
			clientID:        "00000000-0000-4000-8000-000000000005"
			clientAssertion: "spiffe"
			forwardClaims: {"X-Remote-User": "preferred_username"}
		}
	}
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
