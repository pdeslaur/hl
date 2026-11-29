package hl

import (
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/tailscale"
)

// #Service is a service: service.#Service, its pod, and a field for each
// facet hl's modules register, its options. Each package defines its facet's
// options beside its Go code.
#Service: {
	service.#Service
	tailnet?: tailscale.#Tailnet
}
