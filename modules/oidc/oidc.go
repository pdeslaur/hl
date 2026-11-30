// Package oidc extends a service with an oidc field, authenticating its
// app's own OIDC client with the service's JWT-SVID through an oidc-relay
// sidecar.
package oidc

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.oidc", func() any { return new(OIDC) })
}

// OIDC mirrors #OIDC, a service's oidc field.
type OIDC struct {
	Issuer string `json:"issuer"`
	Image  string `json:"image"`
}

// Extend adds nothing: #Extension adds the relay to the service's
// containers.
func (*OIDC) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
