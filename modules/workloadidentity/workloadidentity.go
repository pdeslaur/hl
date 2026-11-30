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
