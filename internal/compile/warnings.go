package compile

import (
	"fmt"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/standard"
)

// Warnings returns the warnings of the services' modules, by service.
func Warnings(s *spec.Spec, services []string) ([]string, error) {
	var out []string
	for _, name := range services {
		m, err := standard.Modules.Decode(s.Services[name])
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		if w, ok := m.(modules.Warner); ok {
			out = append(out, w.Warnings()...)
		}
	}
	return out, nil
}

// Unbacked returns the service's named volumes that no backup holds, which
// moving it to another host would leave behind.
func Unbacked(s *spec.Spec, name string) ([]string, error) {
	raw, ok := s.Services[name]
	if !ok {
		return nil, fmt.Errorf("no service %q in the spec", name)
	}
	m, err := standard.Modules.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	u, ok := m.(interface{ Unbacked() []string })
	if !ok {
		return nil, nil
	}
	return u.Unbacked(), nil
}
