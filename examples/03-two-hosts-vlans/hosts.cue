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

hosts: pi: {
	platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
	link: "eth0"
	ssh: host: "pi.example.com"
}

hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv01.example.com"
}
