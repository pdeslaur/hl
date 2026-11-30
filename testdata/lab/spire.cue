package lab

import (
	"encoding/json"

	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// A SPIRE server whose registration entries come from the services that set
// spiffe, applied by a one-shot reconciler once the server is healthy.
services: "spire-server": {
	host:    "pi02"
	uid:     2004
	network: "identity"
	backup: exclude: ["keys"]
	files: "entries.json": json.Indent(json.Marshal(_entries.entries), "", "  ") + "\n"
	containers: app: {
		image:      "ghcr.io/spiffe/spire-server:1.16.0"
		autoUpdate: "off"
		health: cmd: #"["/opt/spire/bin/spire-server", "healthcheck", "-socketPath", "/opt/spire/admin/api.sock"]"#
		notify: "healthy"
		volumes: {
			"/opt/spire/data":  "data"
			"/opt/spire/keys":  "keys"
			"/opt/spire/admin": "admin"
		}
	}
	containers: entries: {
		image:   "ghcr.io/pdeslaur/spire-entries:latest"
		oneshot: true
		env: {
			ENTRIES_FILE: "/etc/spire/entries.json"
			ID_PREFIX:    _entries.prefix
			SOCKET_PATH:  "/opt/spire/admin/api.sock"
		}
		volumes: {
			"/opt/spire/admin":        "admin"
			"/etc/spire/entries.json": "~/.config/entries.json:ro"
		}
		requires: ["app"]
		after: ["app"]
	}
	// Its master, sealed to the host's TPM, decrypted into memory at boot.
	credentials: master: {container: "keybroker", path: "/var/lib/keybroker/master"}
	containers: keybroker: {
		image: "ghcr.io/pdeslaur/keybroker:latest"
		exec:  "serve"
		env: {
			MASTER_FILE:   "/var/lib/keybroker/master"
			MASTER_CREATE: "false"
		}
	}
}

// SPIRE gives services and hosts' units their identities: hl adds an agent
// to each host using one.
identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	agent: {
		sha256: arm64: "3333333333333333333333333333333333333333333333333333333333333333"
		trustBundleURL: "https://oidc.example.com/keys"
	}
}

_entries: spire.#Entries & {
	trustDomain: identity.trustDomain
	"hosts": {for n, h in hosts {(n): workloads: {for _, m in h.modules if m.module == "logs.journal" {(m.name): m.unit}}}}
	agents: {
		pi01: [
			(spire.#DevIDAgentID & {trustDomain: identity.trustDomain, certificate: _devid.pi01}).id,
			(spire.#DevIDAgentID & {trustDomain: identity.trustDomain, certificate: _devid.pi01Next}).id,
		]
		pi02: [(spire.#DevIDAgentID & {trustDomain: identity.trustDomain, certificate: _devid.pi02}).id]
	}
	"services": {for n, s in services {(n): {
		host: s.host
		uid:  s.uid
		if s.workloadidentity != _|_ {workloadidentity: s.workloadidentity}
		if s.backup.restic.offsite != _|_ {offsite: {}}
	}}}
}

// DevID certificates made by hl host devid. pi01's is being replaced, as
// after its TPM was cleared, so its services' entries are repeated for both
// of its agent's IDs until it attests with the new one.
_devid: {
	pi01: """
		-----BEGIN CERTIFICATE-----
		MIIBUDCB+KADAgECAhQxiKcfv7v/ZGsJaGOUz/iCUXkiUTAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAxMB4XDTI2MTExODIxMjM1M1oXDTI2MTExOTIxMjM1M1ow
		DzENMAsGA1UEAwwEcGkwMTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABJolDYpf
		/KrF5dFqtRFNLHGpwfr7aWptSesRFg7fOpsFqfuJm/9luAdA1kUhAlDuz31lh4gr
		ESDEjx3JXEgR73ejMjAwMB0GA1UdDgQWBBSv7oF6gBEGgSW+kdLYZpRVzcN4sTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0cAMEQCIDjEHNiFUVV932zdJRy8
		sLOE/z+u9bH3kd0gLu82mIUoAiAso5plsBfmsc+OrQlB2equdaBXD5W6SoYAlQNG
		QOUGUQ==
		-----END CERTIFICATE-----
		"""
	pi02: """
		-----BEGIN CERTIFICATE-----
		MIIBUjCB+KADAgECAhR3sYuBTFXzAS3SGSo+BzrT9ipHejAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAyMB4XDTI2MTExODIxMjM1M1oXDTI2MTExOTIxMjM1M1ow
		DzENMAsGA1UEAwwEcGkwMjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABD48xiFE
		esoohK0fTlIwf+gLTM25PuqywiKPuqbCEzsOd7qTgjSEYM1qWROP75yIkP3IpyN6
		LRutlAiFfVs7kCSjMjAwMB0GA1UdDgQWBBSnOMIXbGUr/w3SsGm/CWBZRlrnZTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0kAMEYCIQDF5m4z3LC6Bz7HT7To
		GyZ2wCx7zFl9UuzZ2Fu4OR1p7gIhAIuwexpmxW9bO7F0tvmPueT95bJ9td6RYkoD
		KglUMQw2
		-----END CERTIFICATE-----
		"""
	pi01Next: """
		-----BEGIN CERTIFICATE-----
		MIIBUTCB+KADAgECAhRZSSsHA5J1N7h6YBvDdce5Dntz/jAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAxMB4XDTI2MTExODIxNDgwMloXDTI2MTExOTIxNDgwMlow
		DzENMAsGA1UEAwwEcGkwMTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABDcu6gy2
		JPf3pevVBNYW9DSsG64ZLLRcp4F51tWAU1rA5t2GOZwyzJT5hTkUsG9yD9mMPi8S
		9/E4ll1VDc7jWh6jMjAwMB0GA1UdDgQWBBSU6dZKQOuGHCm2BYjbnFa8BA+gqTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0gAMEUCIQCR3v87FOx+uIWKmhMS
		HoxShJYs+T9i4F7tdL4bYksXCQIgK9fMVfl594u18TkOS3Ik/iUpdiCXnH3Kame9
		AdGKIGE=
		-----END CERTIFICATE-----
		"""
}
