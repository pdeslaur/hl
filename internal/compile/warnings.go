package compile

import (
	"fmt"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

// Warnings returns the warnings of the services' modules, by service.
func Warnings(s *spec.Spec, services []string) ([]string, error) {
	var out []string
	for _, name := range services {
		m, h, err := service(s, name)
		if err != nil {
			return nil, err
		}
		w, ok := m.(modules.Warner)
		if !ok {
			continue
		}
		warnings, err := w.Warnings(h)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		out = append(out, warnings...)
	}
	return out, nil
}

// unbacker is a service whose named volumes a backup may not hold.
type unbacker interface {
	Unbacked(h modules.Host) ([]string, error)
}

// Unbacked returns the service's named volumes that no backup holds, which
// moving it to another host would leave behind: its containers', and those
// its facets add.
func Unbacked(s *spec.Spec, name string) ([]string, error) {
	m, h, err := service(s, name)
	if err != nil {
		return nil, err
	}
	u, ok := m.(unbacker)
	if !ok {
		return nil, nil
	}
	volumes, err := u.Unbacked(h)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	return volumes, nil
}
