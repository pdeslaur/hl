package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

// Every host's own layer. hl adds what the services placed on it need: their
// macvlans, restic, a VLAN interface for each of their networks, and their
// NFS mounts.
hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}

hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv01.example.com"
}

hosts: srv02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "srv02.example.com"
	link: "enp1s0"
	// Its shares' mount points under MicroOS's read-only /mnt.
	nas: tmpfs: "/mnt"
}
