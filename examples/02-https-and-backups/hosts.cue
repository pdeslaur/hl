package lab

import "github.com/pdeslaur/hl/schema"

// 01's Pi, its platform from a preset, and its Ethernet for the macvlan.
hosts: pi: {
	platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
	link: "eth0"
	ssh: host: "pi.example.com"
}
