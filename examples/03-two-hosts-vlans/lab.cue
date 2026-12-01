package lab

import "github.com/pdeslaur/hl"

hl.#Lab

networks: {
	dmz: macvlan: vlan:  10
	apps: macvlan: vlan: 60
}

// The NAS that services' media and backups come from. A host mounts the
// shares its services use.
nas: {
	server: "nas.example.com"
	shares: {
		backups: export: "/export/backups"
		media: export:   "/export/media"
	}
}
