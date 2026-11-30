// Package matrix extends a service with a matrix field, giving its app an
// end-to-end encrypted Matrix session through a matrix-relay sidecar.
package matrix

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.matrix", func() any { return new(Matrix) })
}

// Matrix mirrors #Matrix, a service's matrix field.
type Matrix struct {
	Homeserver string `json:"homeserver"`
	STS        struct {
		Service  string `json:"service"`
		Audience string `json:"audience"`
	} `json:"sts"`
	AllowedUsers []string `json:"allowedUsers"`
	InboundURL   string   `json:"inboundURL,omitempty"`
	Image        string   `json:"image"`
}

// Extend adds nothing: #Extension adds the relay to the service's
// containers, and its call to mtls.
func (*Matrix) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
