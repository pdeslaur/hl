package lab

import "github.com/pdeslaur/hl"

hl.#Lab

// The home network, untagged on the host's link: a service on it gets a
// macvlan of its own, its address from the router's DHCP.
networks: lan: macvlan: {}
