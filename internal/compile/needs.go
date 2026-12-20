package compile

import (
	"encoding/json"
	"fmt"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

// instance is a host module to render, by the name it renders as.
type instance struct {
	name   string
	module modules.Module
}

// providers returns the host modules providing what the host's services,
// and the host itself, ask of it, through the registered capability providers.
func providers(s *spec.Spec, host string, hostModules []instance) ([]instance, error) {
	h := s.Hosts[host]
	var reqs []modules.CapabilityRequest
	for _, name := range h.Services {
		m, err := modules.Decode(s.Services[name])
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		if r, ok := m.(modules.Requester); ok {
			reqs = append(reqs, modules.CapabilityRequest{From: name, Needs: r.Needs()})
		}
	}
	for _, name := range h.Workloads {
		m, err := modules.Decode(s.Workloads[name])
		if err != nil {
			return nil, fmt.Errorf("workload %s: %w", name, err)
		}
		if r, ok := m.(modules.Requester); ok {
			reqs = append(reqs, modules.CapabilityRequest{From: name, Needs: r.Needs()})
		}
	}
	// Host modules asking for capabilities, such as a unit with a SPIFFE ID.
	for _, in := range hostModules {
		if r, ok := in.module.(modules.Requester); ok {
			reqs = append(reqs, modules.CapabilityRequest{From: "hosts." + host + ".modules." + in.name, Needs: r.Needs()})
		}
	}
	// The VLANs of the networks the host declares beyond its services'.
	for _, n := range h.VLANs {
		m := s.Networks[n].Macvlan
		if m == nil || m.VLAN == 0 {
			return nil, fmt.Errorf("vlans: %s is not a tagged macvlan network", n)
		}
		reqs = append(reqs, modules.CapabilityRequest{
			From:  "hosts." + host + ".vlans",
			Needs: modules.Needs{VLANs: []modules.VLAN{{ID: m.VLAN, MTU: m.MTU}}},
		})
	}
	hs := modules.HostSpec{
		Name: host, Platform: h.Platform, Link: h.Link,
		Shims: h.Shims,
		Lab: map[string]json.RawMessage{
			"nas":      s.NAS,
			"identity": s.Identity,
		},
		HostConfig: map[string]json.RawMessage{
			"nas":      h.NAS,
			"identity": h.Identity,
		},
	}
	provided, err := modules.Provide(hs, reqs)
	if err != nil {
		return nil, err
	}
	out := make([]instance, len(provided))
	for i, hm := range provided {
		out[i] = instance{hm.Name, hm.Module}
	}
	return out, nil
}
