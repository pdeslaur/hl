package lab

import "github.com/pdeslaur/home-infra/hl/schema"

networks: [string]: schema.#Network

networks: {
	dmz: vlan: 10
	vpn: {vlan: 20, mtu: 1384, acmePropagationDelay: "2m"}
	lan: {}
}
