// Package compile turns the spec into one Bundle per host by rendering the
// host's module instances. It does no I/O: secrets and downloads stay
// references, resolved later by hl.
package compile

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
)

// Host compiles the bundle of the named host. Instances render in the order
// of their names.
func Host(s *spec.Spec, name string) (*bundle.Bundle, error) {
	h, ok := s.Hosts[name]
	if !ok {
		return nil, fmt.Errorf("no host %q in the spec", name)
	}

	instances := slices.Sorted(maps.Keys(h.Modules))
	var ms []instance
	for _, inst := range instances {
		m, err := modules.Decode(h.Modules[inst])
		if err != nil {
			return nil, fmt.Errorf("host %s, module %s: %w", name, inst, err)
		}
		ms = append(ms, instance{inst, m})
	}
	ps, err := providers(s, name, ms)
	if err != nil {
		return nil, fmt.Errorf("host %s: %w", name, err)
	}
	ms = append(ms, ps...)

	b := &bundle.Bundle{Host: name, Scope: wire.ScopeHost, Platform: h.Platform}
	owners := map[string]string{}
	for _, in := range ms {
		inst, m := in.name, in.module
		bld := modules.NewBuilder(b, inst, owners)
		if err := m.Render(modules.Host{Name: name, Platform: h.Platform, Link: h.Link}, bld); err != nil {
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

// Service compiles the bundle of a service, scoped to it, for the host it
// names.
func Service(s *spec.Spec, name string) (*bundle.Bundle, error) {
	m, h, err := service(s, name)
	if err != nil {
		return nil, err
	}
	if name == s.IdentityServer() {
		if err := checkAgentCertificates(s); err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
	}
	return renderScoped("service", name, m, h)
}

// Workload compiles the bundle of a workload, scoped to it, for the host it
// names.
func Workload(s *spec.Spec, name string) (*bundle.Bundle, error) {
	m, h, err := workload(s, name)
	if err != nil {
		return nil, err
	}
	return renderScoped("workload", name, m, h)
}

// renderScoped renders the bundle of a service or workload, as kind says,
// scoped to it, for the host it runs on.
func renderScoped(kind, name string, m modules.Module, h modules.Host) (*bundle.Bundle, error) {
	b := &bundle.Bundle{Host: h.Name, Scope: name, Platform: h.Platform}
	bld := modules.NewBuilder(b, name, map[string]string{})
	if err := m.Render(h, bld); err != nil {
		return nil, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	if err := bld.Err(); err != nil {
		return nil, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	if err := checkPackages(b); err != nil {
		return nil, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	return b, nil
}

// CheckHost compiles the bundles of the named host, its services and its
// workloads, and refuses two that add the same file. Each is applied on its
// own, so the last one applied would silently replace the other's file.
func CheckHost(s *spec.Spec, name string) error {
	b, err := Host(s, name)
	if err != nil {
		return err
	}
	bundles := []*bundle.Bundle{b}
	for _, svc := range s.Hosts[name].Services {
		b, err := Service(s, svc)
		if err != nil {
			return err
		}
		bundles = append(bundles, b)
	}
	for _, w := range s.Hosts[name].Workloads {
		b, err := Workload(s, w)
		if err != nil {
			return err
		}
		bundles = append(bundles, b)
	}

	owners := map[string]string{}
	for _, b := range bundles {
		owner := b.Scope
		if owner == wire.ScopeHost {
			owner = "the host's own layer"
		}
		for _, f := range b.Files {
			if other, ok := owners[f.Path]; ok {
				return fmt.Errorf("host %s: %s is added by both %s and %s", name, f.Path, other, owner)
			}
			owners[f.Path] = owner
		}
	}
	return nil
}

// service decodes the named service, and returns it with the host it runs
// on, as it renders for it.
func service(s *spec.Spec, name string) (modules.Module, modules.Host, error) {
	return decodeScoped(s, "service", name, s.Services, HostOf(s, name), "enabled")
}

// workload decodes the named workload, and returns it with the host it runs
// on, as it renders for it.
func workload(s *spec.Spec, name string) (modules.Module, modules.Host, error) {
	return decodeScoped(s, "workload", name, s.Workloads, WorkloadHostOf(s, name), "placed")
}

// decodeScoped decodes the named service or workload, as kind says, from
// specs, and returns it with host, as it renders for it. placed is the word
// for running on a host, "enabled" or "placed", in the error for an empty host.
func decodeScoped(s *spec.Spec, kind, name string, specs map[string]json.RawMessage, host, placed string) (modules.Module, modules.Host, error) {
	raw, ok := specs[name]
	if !ok {
		return nil, modules.Host{}, fmt.Errorf("no %s %q in the spec", kind, name)
	}
	if host == "" {
		return nil, modules.Host{}, fmt.Errorf("%s %s is not %s on any host", kind, name, placed)
	}
	m, err := modules.Decode(raw)
	if err != nil {
		return nil, modules.Host{}, fmt.Errorf("%s %s: %w", kind, name, err)
	}
	h := s.Hosts[host]
	return m, modules.Host{Name: host, Platform: h.Platform, Link: h.Link}, nil
}

// checkPackages rejects packages on a host without a package manager: the
// JetKVM's binaries ship in the bundle.
func checkPackages(b *bundle.Bundle) error {
	if len(b.Packages) > 0 && b.Platform.Packages == "" {
		return fmt.Errorf("packages %v need a package manager, which %s's platform doesn't have", b.Packages, b.Host)
	}
	return nil
}

// HostOf returns the host the service names, or "".
func HostOf(s *spec.Spec, service string) string {
	return hostListing(s, service, func(h spec.Host) []string { return h.Services })
}

// WorkloadHostOf returns the host the workload names, or "".
func WorkloadHostOf(s *spec.Spec, workload string) string {
	return hostListing(s, workload, func(h spec.Host) []string { return h.Workloads })
}

// hostListing returns the first host, by name, whose list has name, or "".
func hostListing(s *spec.Spec, name string, list func(spec.Host) []string) string {
	for _, host := range s.HostNames() {
		if slices.Contains(list(s.Hosts[host]), name) {
			return host
		}
	}
	return ""
}
