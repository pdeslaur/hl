// Package edge is the concept of reaching a service from the internet
// through a host outside the home, which passes traffic in, with nothing
// open at home: the edge facet. Its implementations, such as cloudflared and
// wireguard, register as edge.<key>.
package edge

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.edge", func() any { return new(Edge) })
}

// Edge mirrors #Edge, a service's edge field, and its implementation.
type Edge struct {
	Domains []string `json:"domains,omitempty"`
	Ports   []int    `json:"ports,omitempty"`
	// Impl is the edge, named by its key.
	Impl Implementation `json:"-"`
}

// Implementation is an edge passing the internet's traffic in to the
// service.
type Implementation interface {
	// Extend connects the service to the edge, carrying e's domains and
	// ports, or refusing those it can't carry.
	Extend(s modules.Service, e *Edge, p *pod.Pod, b *modules.Builder) error
}

// UnmarshalJSON decodes the shared options and the implementation's.
func (e *Edge) UnmarshalJSON(data []byte) error {
	type plain Edge
	impl, err := modules.DecodeConcept("edge", data, (*plain)(e))
	if err != nil {
		return err
	}
	return modules.As(impl, &e.Impl, "edge")
}

// Implementation returns the edge.
func (e *Edge) Implementation() any { return e.Impl }

// Extend connects the service to the edge.
func (e *Edge) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	return e.Impl.Extend(s, e, p, b)
}
