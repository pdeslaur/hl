package modules

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// HostSpec is what a capability provider knows about a host and its lab.
type HostSpec struct {
	Host
	// Shims are the untagged networks the host has a shim on.
	Shims []string
	// Lab holds top-level lab configuration sections (e.g. "nas", "identity")
	// as raw JSON for providers to decode their own options.
	Lab map[string]json.RawMessage
	// HostConfig holds host-level configuration sections (e.g. "nas",
	// "identity") as raw JSON for providers to decode their own options.
	HostConfig map[string]json.RawMessage
}

// CapabilityRequest is what one requester (a service, host module, or host
// setting) asks of its host.
type CapabilityRequest struct {
	From  string
	Needs Needs
}

// Provider answers capability requests for a host, returning the host modules
// to render (or nil if none are needed).
type Provider interface {
	Provide(h HostSpec, reqs []CapabilityRequest) ([]HostModule, error)
}

// ProviderFunc adapts a function to Provider.
type ProviderFunc func(h HostSpec, reqs []CapabilityRequest) ([]HostModule, error)

func (f ProviderFunc) Provide(h HostSpec, reqs []CapabilityRequest) ([]HostModule, error) {
	return f(h, reqs)
}

type registeredProvider struct {
	name     string
	order    int
	provider Provider
}

var providers []registeredProvider

// RegisterProvider registers a capability provider under name from a package's
// init. Providers with order < 0 render before named modules in ascending
// order (e.g. foundational layers like podman, netns, and vlans); providers
// with order >= 0 merge with Needs.Modules and render sorted by module name.
func RegisterProvider(name string, order int, p Provider) {
	for _, existing := range providers {
		if existing.name == name {
			panic(fmt.Sprintf("capability provider %s is registered twice", name))
		}
	}
	providers = append(providers, registeredProvider{name: name, order: order, provider: p})
	slices.SortFunc(providers, func(a, b registeredProvider) int {
		if c := cmp.Compare(a.order, b.order); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})
}

// Provide merges capability requests for h, runs every registered provider,
// and returns the host modules to render in deterministic order. Two requests
// contradicting each other fail, naming both requesters.
func Provide(h HostSpec, reqs []CapabilityRequest) ([]HostModule, error) {
	var foundational []HostModule
	asked := map[string]Module{}
	from := map[string]string{}

	addAsked := func(name, requester string, mod Module) error {
		prev, ok := asked[name]
		if !ok {
			asked[name], from[name] = mod, requester
			return nil
		}
		m, err := mergeModule(prev, mod)
		if err != nil {
			return fmt.Errorf("%s and %s ask for different %s modules: %w", from[name], requester, name, err)
		}
		asked[name] = m
		return nil
	}

	for _, r := range reqs {
		for _, req := range r.Needs.Modules {
			if err := addAsked(req.Name, r.From, req.Module); err != nil {
				return nil, err
			}
		}
	}

	for _, p := range providers {
		ms, err := p.provider.Provide(h, reqs)
		if err != nil {
			return nil, err
		}
		if p.order < 0 {
			foundational = append(foundational, ms...)
			continue
		}
		for _, hm := range ms {
			if err := addAsked(hm.Name, p.name, hm.Module); err != nil {
				return nil, err
			}
		}
	}

	out := foundational
	for _, name := range slices.Sorted(maps.Keys(asked)) {
		out = append(out, HostModule{Name: name, Module: asked[name]})
	}
	return out, nil
}

// mergeModule returns the module serving two requests for the same name:
// either, if they're equal, or what they merge into.
func mergeModule(a, b Module) (Module, error) {
	if m, ok := a.(Merger); ok && reflect.TypeOf(a) == reflect.TypeOf(b) {
		return m.Merge(b)
	}
	if !reflect.DeepEqual(a, b) {
		return nil, fmt.Errorf("%T and %T differ", a, b)
	}
	return a, nil
}
