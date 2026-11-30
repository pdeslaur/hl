package spire

import (
	"encoding/json"
	"list"
	"strings"

	"github.com/pdeslaur/hl/schema"
)

// #Server is the SPIRE server's service as hl.#Lab fills it in from the
// lab's identity: the server, attesting hosts' agents by their DevIDs; a
// one-shot reconciler applying entries once the server is healthy; and the
// key broker, deriving services' secrets from a master sealed to the host's
// TPM. hl.#Lab adds the bundle publisher's credentials as the secrets
// AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY. The lab's service entry sets
// the rest: host, uid, network, backup, and containers of its own, such as
// one publishing the JWKS, which may list those secrets.
#Server: {
	identity: schema.#SPIRE
	sidecars: schema.#Sidecars
	// The registration entries, from #Entries.
	entries: #Entries
	// How the hosts' agents attest, and the certificates they may attest
	// with, by host: the current one, then the one replacing it.
	agents: [string]: {attest: "tpm_devid" | "x509pop", certificates: [...string]}

	// entries, past the container of the same name.
	let _entries = entries
	let _admin = "/opt/spire/admin/api.sock"
	let _conf = "/opt/spire/conf/server"
	let _s3 = identity.server.bundlePublisher.s3
	let _s3Secrets = ["AWS_ACCESS_KEY_ID,type=env", "AWS_SECRET_ACCESS_KEY,type=env"]
	let _hosts = list.SortStrings([for h, _ in agents {h}])

	// The certificates the server trusts, by node attestor.
	_devidPEM: strings.Join([for h in _hosts if agents[h].attest == "tpm_devid" for c in agents[h].certificates {strings.TrimSpace(c) + "\n"}], "")
	_x509popPEM: strings.Join([for h in _hosts if agents[h].attest == "x509pop" for c in agents[h].certificates {strings.TrimSpace(c) + "\n"}], "")
	_ekPEM: strings.Join([for c in identity.server.endorsementCAs {strings.TrimSpace(c) + "\n"}], "")

	service: {
		// The key broker and the lab's own containers use the Workload API.
		workloadidentity: {}
		// The key broker's master, sealed to the host's TPM, decrypted into
		// memory at boot, in no backup.
		credentials: master: {container: "keybroker", path: "/var/lib/keybroker/master"}
		files: {
			"server.conf":  _serverConf
			"entries.json": json.Indent(json.Marshal(_entries.entries), "", "  ") + "\n"
			if _devidPEM != "" {
				"devid.pem": _devidPEM
				"ek.pem":    _ekPEM
			}
			if _x509popPEM != "" {"x509pop.pem": _x509popPEM}
		}

		containers: app: {
			image: identity.server.image
			exec:  "-config \(_conf)/server.conf"
			if _s3 != _|_ {secrets: _s3Secrets}
			health: cmd: #"["/opt/spire/bin/spire-server", "healthcheck", "-socketPath", "\#(_admin)"]"#
			notify: "healthy"
			volumes: {
				"/opt/spire/data":      "data"
				"/opt/spire/keys":      "keys"
				"/opt/spire/admin":     "admin"
				"\(_conf)/server.conf": "~/.config/server.conf:ro"
				if _devidPEM != "" {
					"\(_conf)/devid.pem": "~/.config/devid.pem:ro"
					"\(_conf)/ek.pem":    "~/.config/ek.pem:ro"
				}
				if _x509popPEM != "" {"\(_conf)/x509pop.pem": "~/.config/x509pop.pem:ro"}
			}
		}

		// Reconciles the entries whose IDs start with entries.prefix with
		// entries.json.
		containers: entries: {
			image:   sidecars.spireEntries
			oneshot: true
			env: {
				ENTRIES_FILE: "/etc/spire/entries.json"
				ID_PREFIX:    _entries.prefix
				SOCKET_PATH:  _admin
			}
			volumes: {
				"/opt/spire/admin":        "admin"
				"/etc/spire/entries.json": "~/.config/entries.json:ro"
			}
			requires: ["app"]
			after: ["app"]
		}

		containers: keybroker: {
			image:       sidecars.keybroker
			exec:        "serve"
			workloadAPI: true
			notify:      "true"
			env: {
				MASTER_FILE: "/var/lib/keybroker/master"
				// A new master would change every derived secret.
				MASTER_CREATE: "false"
			}
		}
	}

	_serverConf: """
		server {
		    bind_address = "0.0.0.0"
		    bind_port = "\(identity.server.port)"
		    trust_domain = "\(identity.trustDomain)"
		    data_dir = "/opt/spire/data"
		    # The image's default directory belongs to its uid 1000.
		    socket_path = "\(_admin)"
		    log_level = "INFO"
		\(_jwtIssuer)    # Never ec-p384: GCP rejects it.
		    jwt_key_type = "ec-p256"
		    # Outlives a day of server downtime; CAs last six SVID lifetimes.
		    default_x509_svid_ttl = "36h"
		    ca_ttl = "216h"
		    default_jwt_svid_ttl = "5m"
		}

		plugins {
		    DataStore "sql" {
		        plugin_data {
		            database_type = "sqlite3"
		            connection_string = "/opt/spire/data/datastore.sqlite3"
		        }
		    }

		    KeyManager "disk" {
		        plugin_data {
		            keys_path = "/opt/spire/keys/keys.json"
		        }
		    }
		\(_nodeAttestor)\(_x509popAttestor)\(_bundlePublisher)}

		health_checks {
		    listener_enabled = true
		    bind_address = "0.0.0.0"
		    bind_port = "8080"
		    live_path = "/live"
		    ready_path = "/ready"
		}

		"""
	_jwtIssuer:  *"" | string
	if identity.server.jwtIssuer != _|_ {
		_jwtIssuer: "    jwt_issuer = \"\(identity.server.jwtIssuer)\"\n"
	}
	_nodeAttestor: *"" | string
	if _devidPEM != "" {
		_nodeAttestor: """

			    NodeAttestor "tpm_devid" {
			        plugin_data {
			            devid_ca_path = "\(_conf)/devid.pem"
			            endorsement_ca_path = "\(_conf)/ek.pem"
			        }
			    }

			"""
	}

	// Hosts without a TPM, each certificate its own CA.
	_x509popAttestor: *"" | string
	if _x509popPEM != "" {
		_x509popAttestor: """

			    NodeAttestor "x509pop" {
			        plugin_data {
			            ca_bundle_path = "\(_conf)/x509pop.pem"
			        }
			    }

			"""
	}
	_bundlePublisher: *"" | string
	if _s3 != _|_ {
		_bundlePublisher: """

			    # The agents' bootstrap trust.
			    BundlePublisher "aws_s3" {
			        plugin_data {
			            endpoint = "\(_s3.endpoint)"
			            region = "\(_s3.region)"
			            bucket = "\(_s3.bucket)"
			            object_key = "\(_s3.key)"
			            format = "spiffe"
			        }
			    }

			"""
	}
}
