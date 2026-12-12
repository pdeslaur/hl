// Package workloadidentity is the concept of giving a service's processes a
// SPIFFE ID, spiffe://<trust domain>/svc/<name>, which they prove with
// SVIDs: the workloadidentity facet. Its implementations, such as spire,
// register as workloadidentity.<key>, and may give hosts identities too.
package workloadidentity

import (
	"errors"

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

// HostAgent is how a host's workload-identity agent serves host and system
// units (modules asking for Needs.SPIFFE). Implementations providing a host
// agent register one from their init with RegisterHostAgent.
type HostAgent interface {
	// Unit returns the host agent's systemd unit, which units fetching SVIDs
	// order themselves after.
	Unit() string
	// FetchX509 returns the command writing a workload's X.509-SVID
	// (svid.0.pem, svid.0.key) and trust bundle (bundle.0.pem) into dir.
	FetchX509(dir string) string
	// GCPSVID returns the command printing a JWT-SVID for audience in
	// Google's executable-sourced credentials format.
	GCPSVID(audience string) string
}

var hostAgent HostAgent

// RegisterHostAgent registers the host workload-identity agent from an
// implementation's init.
func RegisterHostAgent(a HostAgent) {
	if hostAgent != nil {
		panic("workloadidentity: host agent is registered twice")
	}
	hostAgent = a
}

// Host returns the registered host workload-identity agent, or an error if
// none is registered.
func Host() (HostAgent, error) {
	if hostAgent == nil {
		return nil, errors.New("no host workload identity agent is registered")
	}
	return hostAgent, nil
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
