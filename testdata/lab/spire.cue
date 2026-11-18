package lab

import (
	"encoding/json"

	"github.com/pdeslaur/home-infra/hl/modules/spire"
)

// A SPIRE server whose registration entries come from the services that set
// spiffe, applied by a one-shot reconciler once the server is healthy.
services: "spire-server": {
	uid:     2004
	network: "lan"
	noBackup: ["keys"]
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
}

_spire: trustDomain: "example.com"

_entries: spire.#Entries & {
	trustDomain: _spire.trustDomain
	"hosts": {for n, h in hosts {(n): services: h.services}}
	agents: {
		pi01: [
			(spire.#X509PopAgentID & {trustDomain: _spire.trustDomain, host: "pi01"}).id,
			(spire.#DevIDAgentID & {trustDomain: _spire.trustDomain, certificate: _devid.pi01}).id,
		]
		pi02: [(spire.#DevIDAgentID & {trustDomain: _spire.trustDomain, certificate: _devid.pi02}).id]
	}
	"services": {for n, s in services {(n): {
		uid: s.uid
		if s.spiffe != _|_ {spiffe: s.spiffe}
		if s.backup.offsite != _|_ {offsite: {}}
	}}}
}

// DevID certificates made by hl host devid: pi01 is moving to tpm_devid, so
// its services' entries are repeated for both of its agent's IDs.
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
}
