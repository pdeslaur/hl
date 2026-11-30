@extern(embed)

package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

hl.#Lab

networks: {
	dmz: macvlan: vlan:      10
	identity: macvlan: vlan: 30
	infra: macvlan: vlan:    40
	apps: macvlan: vlan:     60
}

nas: server: "nas.example.com"

// SPIFFE identities for the lab's workloads. hl renders the SPIRE server's
// service, its registration entries and the key broker, and adds an agent to
// every host whose services or host modules use an identity. Each agent
// attests with the DevID `hl host devid` made in its host's TPM, read from
// spire/devid/<host>.*.
identity: {
	trustDomain: "lab.example.com"
	// Services' DNS names, which agents, the key broker's callers and mTLS
	// callers dial: <service>.<domain>.
	domain:  "example.com"
	version: "1.14.0"
	server: {
		// The CA of the TPMs' endorsement keys, with which srv02 and srv03
		// prove their DevIDs are in a TPM.
		endorsementCAs: [_ekCA]
		// Publishes the bundle where agents bootstrap from.
		bundlePublisher: s3: {
			endpoint: "https://s3.us-east-1.amazonaws.com"
			region:   "us-east-1"
			bucket:   "lab-spire"
			key:      "bundle"
			accessKeyID: op:     "op://Lab/SPIRE/access-key-id"
			secretAccessKey: op: "op://Lab/SPIRE/secret-access-key"
		}
	}
	agent: {
		// The agents' releases, for the hosts' arches.
		sha256: {
			amd64: "1111111111111111111111111111111111111111111111111111111111111111"
			arm64: "0000000000000000000000000000000000000000000000000000000000000000"
		}
		// The publisher's object, readable by anyone.
		trustBundleURL: "https://lab-spire.s3.us-east-1.amazonaws.com/bundle"
	}
}

_ekCA: _ @embed(file=spire/ek.pem, type=text)

// Single sign-on through one OIDC issuer, for every service's https.auth.
sso: {
	issuer: "https://id.example.com"
	// PocketID accepts a JWT-SVID as a client's credential.
	kind: "pocketid"
}

hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}

// A host without a TPM: its agent attests with a key and certificate on disk.
hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host:        "srv01.example.com"
	identity: attest: "x509pop"
}

hosts: srv02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "srv02.example.com"
	link: "enp1s0"
}

// The identity host runs the SPIRE server alone.
hosts: srv03: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "srv03.example.com"
	link: "enp1s0"
}

services: [string]: {
	timeZone: "America/New_York"
	// SPIRE gives services their identities; ghostunnel carries their mTLS.
	workloadidentity?: spire: {}
	mtls?: ghostunnel: {}
	backup: restic: {
		repository: nfs: export: "/export/backups"
		password: op: "op://Lab/Restic/password"
		// Copied daily to the service's folder of a bucket, as
		// spiffe://<trust domain>/backup/<name>.
		offsite: {
			bucket:   "lab-backups"
			audience: "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/lab/providers/spire"
		}
	}
	// The broker the Caddy, cloudflared and SMTP sidecars act through, as the
	// service's SPIFFE ID: no Cloudflare token on any host.
	cloudflareSTS: url: "https://sts.example.com"
	https?: caddy: acme: {
		email: "admin@example.com"
		dns: cloudflareSTS: {}
	}
}

// hl fills in its containers: the server, its entries reconciler and the key
// broker.
services: "spire-server": {
	host:    "srv03"
	uid:     2010
	network: "identity"
}

// The issuer is the lab's own service; hl only needs its URL.
services: pocketid: {
	host:    "srv02"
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
	host:    "srv02"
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

services: jellyfin: {
	host:    "srv01"
	uid:     2003
	network: "dmz"
	https: {
		port: 8096
		domains: ["media.example.com"]
	}
	mtls: {
		port:   9443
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
			"/media": nfs: {export: "/export/media", ro: true}
		}
	}
}

services: paperless: {
	host:    "srv02"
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
