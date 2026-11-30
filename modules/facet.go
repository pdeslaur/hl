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
	// Spiffe reports whether the service fetches SVIDs from its host's SPIRE
	// agent.
	Spiffe bool
	// CloudflareSTS is the broker its sidecars act through, if it sets one.
	CloudflareSTS *CloudflareSTS
	// Limited are the service's mTLS callers limited to some requests, which
	// its proxy serves.
	Limited []Limited
	// Facets are the service's facets, which a facet finds others among
	// with Find.
	Facets []Facet
}

// CloudflareSTS is a cloudflare-sts broker: its URL and its SPIFFE ID.
type CloudflareSTS struct {
	URL      string `json:"url"`
	SPIFFEID string `json:"spiffeID"`
}

// Limited is an mTLS caller limited to some requests: a sidecar terminates
// its mTLS and forwards to the proxy on 127.0.0.1:Listen, which lets through
// only its requests to Target.
type Limited struct {
	Caller         string
	Listen, Target int
	// Get are the paths it may GET; Requests, the requests it may make.
	Get      []string
	Requests []Request
	// Query replaces each request's query string, when set.
	Query       map[string]string
	DropHeaders []string
}

// Request is a method and a path pattern.
type Request struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Proxy is a facet serving the service over HTTPS, which also serves its
// limited mTLS callers.
type Proxy interface {
	// Ports returns the ports it listens on in the pod, and what each is.
	Ports() map[int]string
	// Hostnames returns the domains it serves.
	Hostnames() []string
}

// Front is a facet in front of the service's proxy, such as a tunnel: it
// dials the proxy on localhost:443 and passes on the client's address in a
// header, which the proxy trusts from it alone.
type Front interface {
	ClientIPHeader() string
}

// Find returns the first of facets implementing T: how facets and the
// service find one another, by what they do rather than by name.
func Find[T any](facets []Facet) (T, bool) {
	for _, f := range facets {
		if t, ok := f.(T); ok {
			return t, true
		}
	}
	var zero T
	return zero, false
}

// Broker returns the cloudflare-sts broker the service's sidecars act
// through, which needs spiffe.
func (s Service) Broker() (*CloudflareSTS, error) {
	if s.CloudflareSTS == nil {
		return nil, fmt.Errorf("sets no cloudflareSTS, which its https, tunnel or smtp acts through")
	}
	if !s.Spiffe {
		return nil, fmt.Errorf("sets no spiffe, which its https, tunnel or smtp acts through cloudflare-sts with")
	}
	return s.CloudflareSTS, nil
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
