// Package workloadidentity is the concept of giving a service's processes a
// SPIFFE ID, spiffe://<trust domain>/svc/<name>, which they prove with
// SVIDs: the workloadidentity facet. Its implementations, such as spire,
// register as workloadidentity.<key>, and may give hosts identities too.
package workloadidentity

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.workloadidentity", func() any { return new(WorkloadIdentity) })
}

// WorkloadIdentity mirrors #WorkloadIdentity, a service's workloadidentity
// field, and its implementation.
type WorkloadIdentity struct {
	DNSNames []string `json:"dnsNames,omitempty"`
	// Impl issues the service's SVIDs, named by its key.
	Impl Implementation `json:"-"`
}

// Implementation issues a service's SVIDs.
type Implementation interface {
	// Extend adds what the service needs to obtain its SVIDs, given w.
	Extend(s modules.Service, w *WorkloadIdentity, p *pod.Pod, b *modules.Builder) error
	// WorkloadAPI returns how the service's containers reach the Workload
	// API, through which they obtain its SVIDs.
	WorkloadAPI() Endpoint
	// JWTSVID returns the command writing a JWT-SVID of the service for
	// audience to path, which a container's unit runs before it starts.
	JWTSVID(audience, path string) string
	// ServiceID returns the SPIFFE ID of the named service.
	ServiceID(service string) string
	// Keybroker returns the URL of the key broker deriving the service's
	// secrets for its SPIFFE ID, and the broker's own SPIFFE ID.
	Keybroker() (url, id string)
	// Check returns an error if the implementation can't give the service a
	// SPIFFE ID, as without the lab's identity plane. The other methods
	// need it to pass.
	Check() error
}

// Endpoint is how a container reaches the Workload API.
type Endpoint struct {
	// Volume mounts it into the container, read-only and not relabeled: it
	// is the host's, not the service's.
	Volume string
	// Address is where the container's processes find it.
	Address string
}

// Env returns the variable telling a process where the Workload API is, as
// SPIFFE's libraries read it.
func (e Endpoint) Env() string { return "SPIFFE_ENDPOINT_SOCKET=" + e.Address }

// Of returns what gives a service with facets its SPIFFE ID, if one does:
// how a facet or the service reaches the Workload API without knowing which
// implementation serves it.
func Of(facets []modules.Facet) (Implementation, bool) {
	w, ok := modules.Find[*WorkloadIdentity](facets)
	if !ok {
		return nil, false
	}
	return w.Impl, true
}

// BrokerSidecar returns a sidecar of service, named <service>-<name>,
// running image, acting through the cloudflare-sts broker at brokerURL as
// profile with the service's JWT-SVIDs, which it fetches through i's
// Workload API.
func BrokerSidecar(i Implementation, service, name, image, brokerURL, profile string) *pod.Container {
	api := i.WorkloadAPI()
	return &pod.Container{
		Image:          image,
		AutoUpdate:     "registry",
		Name:           service + "-" + name,
		DropCapability: []string{"ALL"},
		Environment: []string{
			"BROKER_URL=" + brokerURL,
			pod.QuoteEnv("PROFILE=" + profile),
			api.Env(),
		},
		Group:           "10001",
		NoNewPrivileges: true,
		User:            "10001",
		Volume:          []string{api.Volume},
	}
}

// UnmarshalJSON decodes the shared options and the implementation's.
func (w *WorkloadIdentity) UnmarshalJSON(data []byte) error {
	type plain WorkloadIdentity
	impl, err := modules.DecodeConcept("workloadidentity", data, (*plain)(w))
	if err != nil {
		return err
	}
	return modules.As(impl, &w.Impl, "workloadidentity")
}

// Needs asks for the host's SPIRE agent, which issues the service's SVIDs.
func (w *WorkloadIdentity) Needs() modules.Needs { return modules.Needs{SPIFFE: true} }

// Implementation returns what issues the service's SVIDs.
func (w *WorkloadIdentity) Implementation() any { return w.Impl }

// Extend adds what the service needs to obtain its SVIDs.
func (w *WorkloadIdentity) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	return w.Impl.Extend(s, w, p, b)
}
