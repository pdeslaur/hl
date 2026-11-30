package compile

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
	"github.com/pdeslaur/hl/modules/storage/nfs"
)

// instance is a host module to render, by the name it renders as.
type instance struct {
	name   string
	module modules.Module
}

// request is what one requester, a service, asks of its host.
type request struct {
	from  string
	needs modules.Needs
}

// providers returns the host modules providing what the host's services ask
// of it.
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
	// A shim is on the link, which carries every untagged network.
	var shims []string
	if len(h.Shims) > 0 {
		shims = []string{h.Link}
	}
	out, err := provide(reqs, shims)
	if err != nil {
		return nil, err
	}
	// The NAS's shares, mounted as the host says.
	for i, in := range out {
		if n, ok := in.module.(*nfs.NFS); ok {
			mounts := *n
			if h.NAS.Options != "" {
				mounts.Options = h.NAS.Options
			}
			mounts.Tmpfs = h.NAS.Tmpfs
			out[i].module = &mounts
		}
	}
	return out, nil
}

// provide merges requests and returns the host modules providing them. Two
// requests contradicting each other fail, naming both requesters.
func provide(reqs []request, shims []string) ([]instance, error) {
	var pods, macvlan bool
	// The modules requested by name, and who first asked for each.
	asked := map[string]modules.Module{}
	from := map[string]string{}
	for _, r := range reqs {
		pods = pods || r.needs.Podman
		macvlan = macvlan || r.needs.Macvlan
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
