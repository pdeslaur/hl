package modules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/bundle"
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
	// Namespace is the service's own network namespace, on a macvlan
	// network; nil on another. A facet needing one asks RequireNamespace.
	Namespace *Namespace
	// Spiffe reports whether the service has a SPIFFE ID, which its
	// workloadidentity gives it.
	Spiffe bool
	// CloudflareSTS is the broker its sidecars act through, if it sets one.
	CloudflareSTS *CloudflareSTS
	// Facets are the service's facets, which a facet finds others among
	// with Find.
	Facets []Facet
	// Volumes are the named volumes the containers mount, which a sidecar
	// mounts by pod.VolumeUnit.
	Volumes []string
}

// Namespace is a service's own network namespace, on a macvlan network.
type Namespace struct {
	// Path is the namespace's path, which root enters it by.
	Path string
	// Network is the root unit creating the service's macvlan in it.
	Network string
	// Bind is the system unit marking the namespace ready, which the pod
	// waits for: a unit the pod must not start without orders it after
	// itself.
	Bind string
}

// RequireNamespace returns the service's own network namespace, or an error
// naming the facet needing one: on podman's default network or the host's,
// the service has none.
func (s Service) RequireNamespace(facet string) (*Namespace, error) {
	if s.Namespace == nil {
		return nil, fmt.Errorf("%s needs a macvlan network", facet)
	}
	return s.Namespace, nil
}

// PodmanSecret returns the podman secret name of the service's user, made
// of parts: a change to it restarts the pod.
func (s Service) PodmanSecret(name string, parts ...bundle.Part) bundle.PodmanSecret {
	return bundle.PodmanSecret{User: s.Name, Name: name, Unit: s.Pod, Parts: parts}
}

// ConfigFile returns the file name in the service's ~/.config, owned by
// its user and readable by its containers, made of parts: a change to it
// restarts unit.
func (s Service) ConfigFile(name, unit string, parts ...bundle.Part) bundle.File {
	return bundle.File{Path: s.Config + "/" + name, Owner: s.Owner, Mode: 0o644, Unit: unit, Parts: parts}
}

// CloudflareSTS is a cloudflare-sts broker: its URL and its SPIFFE ID.
type CloudflareSTS struct {
	URL      string `json:"url"`
	SPIFFEID string `json:"spiffeID"`
}

// Find returns the first of facets implementing T, or whose implementation
// does: how facets and the service find one another, by what they do
// rather than by name.
func Find[T any](facets []Facet) (T, bool) {
	for _, f := range facets {
		if t, ok := f.(T); ok {
			return t, true
		}
		if c, ok := f.(Concept); ok {
			if t, ok := c.Implementation().(T); ok {
				return t, true
			}
		}
	}
	var zero T
	return zero, false
}

// NeedsOf returns what facets ask of their host: each facet's request, and
// that of the implementation carrying it out, as Find looks into both.
func NeedsOf(facets []Facet) Needs {
	var n Needs
	for _, f := range facets {
		if r, ok := f.(Requester); ok {
			n = n.With(r.Needs())
		}
		if c, ok := f.(Concept); ok {
			if r, ok := c.Implementation().(Requester); ok {
				n = n.With(r.Needs())
			}
		}
	}
	return n
}

// Broker returns the cloudflare-sts broker the service's sidecars act
// through, which needs workloadidentity.
func (s Service) Broker() (*CloudflareSTS, error) {
	if s.CloudflareSTS == nil {
		return nil, fmt.Errorf("sets no cloudflareSTS, which its https, edge or smtp acts through")
	}
	if !s.Spiffe {
		return nil, fmt.Errorf("sets no workloadidentity, which its https, edge or smtp acts through cloudflare-sts with")
	}
	return s.CloudflareSTS, nil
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
