package compile

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// instance is a host module to render, by the name it renders as.
type instance struct {
	name   string
	module modules.Module
}

// request is what one requester, a service or the host itself, asks of the
// host.
type request struct {
	from  string
	needs modules.Needs
}

// providers returns the host modules providing what the host's services,
// and the host itself, ask of it.
func providers(s *spec.Spec, host string) ([]instance, error) {
	h := s.Hosts[host]
	var reqs []request
	for _, name := range h.Services {
		m, err := modules.Decode(s.Services[name])
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		if r, ok := m.(modules.Requester); ok {
			reqs = append(reqs, request{name, r.Needs()})
		}
	}
	// Host modules asking for capabilities, such as a unit with a SPIFFE ID.
	for _, inst := range slices.Sorted(maps.Keys(h.Modules)) {
		m, err := modules.Decode(h.Modules[inst])
		if err != nil {
			return nil, fmt.Errorf("module %s: %w", inst, err)
		}
		if r, ok := m.(modules.Requester); ok {
			reqs = append(reqs, request{"hosts." + host + ".modules." + inst, r.Needs()})
		}
	}
	// The VLANs of the networks the host declares beyond its services'.
	for _, n := range h.VLANs {
		m := s.Networks[n].Macvlan
		if m == nil || m.VLAN == 0 {
			return nil, fmt.Errorf("vlans: %s is not a tagged macvlan network", n)
		}
		reqs = append(reqs, request{"hosts." + host + ".vlans", modules.Needs{VLANs: []modules.VLAN{{ID: m.VLAN, MTU: m.MTU}}}})
	}
	return provide(reqs, h, s.Identity, s.NAS)
}

// provide merges requests and returns the host modules providing them on h:
// VLANs through its platform's netconfig, SPIFFE IDs through its SPIRE
// agent, from lab, nil for a lab without identity, and shares of nas, nil
// for a lab without one, mounted as h says. Two requests contradicting each
// other fail, naming both requesters.
func provide(reqs []request, h spec.Host, lab *spire.Lab, nas *nfs.NAS) ([]instance, error) {
	// A shim is on the link, which carries every untagged network.
	var shims []string
	if len(h.Shims) > 0 {
		shims = []string{h.Link}
	}
	var agent *spire.Agent
	if lab != nil {
		agent = &spire.Agent{Lab: *lab, DevID: h.Identity.DevID}
		if x := h.Identity.X509Pop; x != nil {
			agent.X509Pop = x.Certificate
		}
	}
	var pods, macvlan bool
	// The modules requested by name, and who first asked for each.
	asked := map[string]modules.Module{}
	from := map[string]string{}
	// The VLANs by id, and who first asked for each.
	vlans := map[int]modules.VLAN{}
	vlanFrom := map[int]string{}
	// The NAS's shares, by name.
	shares := map[string]bool{}
	// The services whose pods mount each share, by its name, sorted.
	sharePods := map[string][]string{}
	for _, r := range reqs {
		pods = pods || r.needs.Podman
		macvlan = macvlan || r.needs.Macvlan
		for _, v := range r.needs.VLANs {
			prev, ok := vlans[v.ID]
			if !ok {
				vlans[v.ID], vlanFrom[v.ID] = v, r.from
				continue
			}
			if prev != v {
				return nil, fmt.Errorf("%s and %s ask for different VLAN %d interfaces: MTU %d and %d", vlanFrom[v.ID], r.from, v.ID, prev.MTU, v.MTU)
			}
		}
		if r.needs.SPIFFE {
			if agent == nil {
				return nil, fmt.Errorf("%s uses a SPIFFE ID, but the lab sets no identity", r.from)
			}
			asked["spire"], from["spire"] = agent, r.from
		}
		for _, share := range r.needs.Shares {
			if nas == nil {
				return nil, fmt.Errorf("%s uses NAS share %s, but the lab sets no nas", r.from, share)
			}
			if _, ok := nas.Shares[share]; !ok {
				return nil, fmt.Errorf("%s uses NAS share %s, which the lab's nas doesn't export", r.from, share)
			}
			shares[share] = true
		}
		for _, p := range r.needs.Pods {
			if !slices.Contains(sharePods[p.Share], p.Service) {
				sharePods[p.Share] = append(sharePods[p.Share], p.Service)
				slices.Sort(sharePods[p.Share])
			}
		}
		for _, req := range r.needs.Modules {
			prev, ok := asked[req.Name]
			if !ok {
				asked[req.Name], from[req.Name] = req.Module, r.from
				continue
			}
			m, err := merge(prev, req.Module)
			if err != nil {
				return nil, fmt.Errorf("%s and %s ask for different %s modules: %w", from[req.Name], r.from, req.Name, err)
			}
			asked[req.Name] = m
		}
	}

	var out []instance
	if pods {
		out = append(out, instance{"podman", &podman.Podman{}})
	}
	if macvlan || len(shims) > 0 {
		out = append(out, instance{"netns", &netns.Netns{Shims: shims}})
	}
	if len(vlans) > 0 {
		var vs []modules.VLAN
		for _, id := range slices.Sorted(maps.Keys(vlans)) {
			vs = append(vs, vlans[id])
		}
		switch h.Platform.NetConfig {
		case "netplan":
			out = append(out, instance{"vlans", &netplan.Netplan{VLANs: vs}})
		case "networkmanager":
			out = append(out, instance{"vlans", &networkmanager.NetworkManager{VLANs: vs}})
		default:
			id := slices.Min(slices.Collect(maps.Keys(vlans)))
			return nil, fmt.Errorf("%s asks for VLAN %d, but the platform sets no netconfig to add it with", vlanFrom[id], id)
		}
	}
	if len(shares) > 0 {
		asked["nas"] = nas.Mounts(slices.Sorted(maps.Keys(shares)), sharePods, h.NAS)
	}
	for _, name := range slices.Sorted(maps.Keys(asked)) {
		out = append(out, instance{name, asked[name]})
	}
	return out, nil
}

// merge returns the module serving two requests for the same name: either,
// if they're equal, or what they merge into.
func merge(a, b modules.Module) (modules.Module, error) {
	if m, ok := a.(modules.Merger); ok && reflect.TypeOf(a) == reflect.TypeOf(b) {
		return m.Merge(b)
	}
	if !reflect.DeepEqual(a, b) {
		return nil, fmt.Errorf("%T and %T differ", a, b)
	}
	return a, nil
}
