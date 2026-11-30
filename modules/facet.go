package modules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/pod"
)

// Facet is a feature of a service, set by a field of the service holding
// its options, decoded with unknown fields rejected. It adds to the
// service's pod and bundle.
type Facet interface {
	Extend(s Service, p *pod.Pod, b *Builder) error
}

// Finisher is a facet that also reads the whole pod, once every facet has
// extended it, as backups do its volumes.
type Finisher interface {
	Finish(s Service, p *pod.Pod, b *Builder) error
}

// Backer is a facet deciding what the service's backups hold. Without one,
// hl warns of the service's named volumes.
type Backer interface {
	// Unbacked returns those of the service's named volumes no backup holds.
	Unbacked(volumes []string) []string
}

// Service is what a facet knows about the service it extends.
type Service struct {
	Name string
	UID  int
	Host Host
	// Owner owns the service's files, as user:group.
	Owner string
	// Home is the service user's home.
	Home string
	// Config is the service's ~/.config.
	Config string
	// Pod is the pod's unit, which a file restarting the pod names.
	Pod string
	// On a macvlan network, NetNS is the pod's network namespace and
	// NetworkService the root unit creating its macvlan in it; empty on
	// another network.
	NetNS, NetworkService string
}

// registered maps a module's id to its constructor.
var registered = map[string]func() any{}

// Register registers a module under id, from a package's init. A facet's id
// is service.<field>, the service field setting it.
func Register(id string, new func() any) {
	if _, dup := registered[id]; dup {
		panic(fmt.Sprintf("module %s is registered twice", id))
	}
	if field, ok := strings.CutPrefix(id, "service."); ok {
		if _, ok := new().(Facet); !ok || field == "" {
			panic(fmt.Sprintf("module %s is not a facet", id))
		}
	}
	registered[id] = new
}

// Facets returns the service fields of the registered facets, sorted.
func Facets() []string {
	var fields []string
	for id := range registered {
		if field, ok := strings.CutPrefix(id, "service."); ok {
			fields = append(fields, field)
		}
	}
	slices.Sort(fields)
	return fields
}

// NewFacet returns the facet a service field sets, if one is registered.
func NewFacet(field string) (Facet, bool) {
	new, ok := registered["service."+field]
	if !ok {
		return nil, false
	}
	return new().(Facet), true
}
