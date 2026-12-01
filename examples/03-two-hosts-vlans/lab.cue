package lab

import "github.com/pdeslaur/hl"

hl.#Lab

networks: {
	// 02's home network.
	lan: macvlan: {}
	// What users reach from outside the home, on its own VLAN.
	dmz: macvlan: vlan: 10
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
