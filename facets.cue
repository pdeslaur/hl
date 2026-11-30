package hl

import (
	"github.com/pdeslaur/hl/modules/restic"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/tailscale"
	wg "github.com/pdeslaur/hl/modules/wireguard"
)

// #Service is a service: service.#Service, its pod, and a field for each
// facet hl's modules register, its options. Each package defines its facet's
// options beside its Go code. A package named like its facet's field is
// imported under another name: the field would hide it.
#Service: {
	service.#Service
	backup?:    restic.#Backup
	tailnet?:   tailscale.#Tailnet
	wireguard?: wg.#WireGuard
}
