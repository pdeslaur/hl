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
	"services": {for n, s in services {(n): {
		uid: s.uid
		if s.spiffe != _|_ {spiffe: s.spiffe}
		if s.backup.offsite != _|_ {offsite: {}}
	}}}
}
