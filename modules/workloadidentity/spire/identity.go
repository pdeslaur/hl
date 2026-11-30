package spire

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("workloadidentity.spire.agent", func() any { return new(Agent) })
	modules.Register("workloadidentity.spire", func() any { return new(Identity) })
}

// Identity mirrors #Identity, a service's workloadidentity.spire.
type Identity struct{}

// Extend adds nothing: the service's containers reach its host's agent
// through SocketDir, and its registration entry comes from #Entries.
func (*Identity) Extend(modules.Service, *workloadidentity.WorkloadIdentity, *pod.Pod, *modules.Builder) error {
	return nil
}
