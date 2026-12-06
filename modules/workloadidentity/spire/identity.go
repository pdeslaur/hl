package spire

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("workloadidentity.spire", func() any { return new(Identity) })
}

// Identity mirrors #Identity, a service's workloadidentity.spire.
type Identity struct{}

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
