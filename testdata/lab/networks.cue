package lab

import "github.com/pdeslaur/hl/schema"

networks: [string]: schema.#Network

networks: {
	dmz: vlan: 10
	vpn: {vlan: 20, mtu: 1384}
	identity: vlan: 30
	lan: {}
}
