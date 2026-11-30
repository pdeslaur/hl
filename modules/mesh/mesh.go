// Package mesh is the concept of reaching a service from a private network
// of known devices, such as a tailnet: the mesh facet. Its implementations,
// such as tailscale, register as mesh.<key>.
package mesh

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.mesh", func() any { return new(Mesh) })
}

// Mesh mirrors #Mesh, a service's mesh field, and its implementation.
type Mesh struct {
	Port int `json:"port"`
	// Impl is the mesh, named by its key.
	Impl Implementation `json:"-"`
}

// Implementation is a mesh the service joins.
type Implementation interface {
	// Extend joins the service to the mesh, serving m's port.
	Extend(s modules.Service, m *Mesh, p *pod.Pod, b *modules.Builder) error
}

// UnmarshalJSON decodes the shared options and the implementation's.
func (m *Mesh) UnmarshalJSON(data []byte) error {
	type plain Mesh
	impl, err := modules.DecodeConcept("mesh", data, (*plain)(m))
	if err != nil {
		return err
	}
	return modules.As(impl, &m.Impl, "mesh")
}

// Implementation returns the mesh.
func (m *Mesh) Implementation() any { return m.Impl }

// Extend joins the service to the mesh.
func (m *Mesh) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	return m.Impl.Extend(s, m, p, b)
}
