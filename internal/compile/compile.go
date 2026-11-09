// Package compile turns the spec into one Bundle per host by rendering the
// host's module instances. It does no I/O: secrets and downloads stay
// references, resolved later by hl.
package compile

import (
	"fmt"
	"slices"
	"sort"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
	"github.com/pdeslaur/home-infra/hl/modules"
	"github.com/pdeslaur/home-infra/hl/modules/registry"
)

// Host compiles the bundle of the named host. Instances render in the order
// of their names.
func Host(s *spec.Spec, name string) (*bundle.Bundle, error) {
	h, ok := s.Hosts[name]
	if !ok {
		return nil, fmt.Errorf("no host %q in the spec", name)
	}

	instances := make([]string, 0, len(h.Modules))
	for inst := range h.Modules {
		instances = append(instances, inst)
	}
	sort.Strings(instances)

	b := &bundle.Bundle{Host: name, Scope: bundle.ScopeHost, Platform: h.Platform}
	owners := map[string]string{}
	for _, inst := range instances {
		m, err := registry.Modules.Decode(h.Modules[inst])
		if err != nil {
			return nil, fmt.Errorf("host %s, module %s: %w", name, inst, err)
		}
		bld := modules.NewBuilder(b, inst, owners)
		if err := m.Render(modules.Host{Name: name, Platform: h.Platform}, bld); err != nil {
			return nil, fmt.Errorf("host %s, module %s: %w", name, inst, err)
		}
		if err := bld.Err(); err != nil {
			return nil, fmt.Errorf("host %s: %w", name, err)
		}
	}
	if err := checkPackages(b); err != nil {
		return nil, fmt.Errorf("host %s: %w", name, err)
	}
	return b, nil
}

// Service compiles the bundle of a service, scoped to it, for the host that
// lists it.
func Service(s *spec.Spec, name string) (*bundle.Bundle, error) {
	raw, ok := s.Services[name]
	if !ok {
		return nil, fmt.Errorf("no service %q in the spec", name)
	}
	host := HostOf(s, name)
	if host == "" {
		return nil, fmt.Errorf("service %s is not enabled on any host", name)
	}
	h := s.Hosts[host]

	m, err := registry.Modules.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	b := &bundle.Bundle{Host: host, Scope: name, Platform: h.Platform}
	bld := modules.NewBuilder(b, name, map[string]string{})
	if err := m.Render(modules.Host{Name: host, Platform: h.Platform}, bld); err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	if err := bld.Err(); err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	if err := checkPackages(b); err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	return b, nil
}

// checkPackages rejects packages on a host without apt: the JetKVM's
// binaries ship in the bundle.
func checkPackages(b *bundle.Bundle) error {
	if len(b.Packages) > 0 && b.Platform.Init != bundle.Systemd {
		return fmt.Errorf("packages %v need apt, which a %s host doesn't have", b.Packages, b.Platform.Init)
	}
	return nil
}

// HostOf returns the host that lists the service, or "".
func HostOf(s *spec.Spec, service string) string {
	for _, name := range s.HostNames() {
		if slices.Contains(s.Hosts[name].Services, service) {
			return name
		}
	}
	return ""
}
