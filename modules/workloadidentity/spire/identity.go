package spire

import (
	"errors"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("workloadidentity.spire", func() any { return new(Identity) })
	workloadidentity.RegisterHostAgent(hostAgent{})
}

type hostAgent struct{}

func (hostAgent) Unit() string { return unit }

func (hostAgent) FetchX509(dir string) string {
	return Bin + " api fetch x509 -socketPath " + Socket + " -write " + dir
}

func (hostAgent) GCPSVID(audience string) string {
	return GCPSVID + " " + audience
}

// Identity mirrors #Identity, a service's workloadidentity.spire.
type Identity struct {
	// Lab is the lab's identity plane, which hl.#Lab sets; nil without one.
	Lab *Lab `json:"identity,omitempty"`
}

// Extend adds nothing: the service's containers reach its host's agent
// through WorkloadAPI, and its registration entry comes from #Entries.
func (*Identity) Extend(modules.Service, *workloadidentity.WorkloadIdentity, *pod.Pod, *modules.Builder) error {
	return nil
}

// WorkloadAPI returns the host's agent's socket, through its directory
// mounted read-only and not relabeled: the agent's, not the service's.
func (*Identity) WorkloadAPI() workloadidentity.Endpoint {
	return workloadidentity.Endpoint{Volume: SocketDir + ":" + SocketDir + ":ro", Address: "unix://" + Socket}
}

// JWTSVID returns the command the agent's helper runs, writing a JWT-SVID
// for audience to path.
func (*Identity) JWTSVID(audience, path string) string {
	return JWTSVID + " " + audience + " " + path
}

// ServiceID returns spiffe://<trust domain>/svc/<service>.
func (i *Identity) ServiceID(service string) string { return i.Lab.ServiceID(service) }

// Keybroker returns the key broker in the SPIRE server's pod, and the
// server's service's SPIFFE ID, which it runs as.
func (i *Identity) Keybroker() (url, id string) {
	return i.Lab.KeybrokerURL(), i.Lab.ServiceID(i.Lab.Server.Service)
}

// Check refuses a service in a lab without identity, whose SPIRE server
// would issue its SVIDs.
func (i *Identity) Check() error {
	if i.Lab == nil {
		return errors.New("the lab sets no identity")
	}
	return nil
}
