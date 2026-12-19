// Package cloudflarests extends a service with a cloudflareSTS field: the
// cloudflare-sts broker its sidecars act through with the service's JWT-SVIDs.
package cloudflarests

import (
	"fmt"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.cloudflareSTS", func() any { return new(CloudflareSTS) })
}

// CloudflareSTS mirrors #CloudflareSTS, a service's cloudflareSTS field.
type CloudflareSTS struct {
	URL string `json:"url"`
}

// Extend adds nothing: facets acting through cloudflare-sts read the broker
// with For.
func (*CloudflareSTS) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }

// Broker is a service's cloudflare-sts broker, with the service's SPIFFE ID
// and Workload API ready for sidecars to act through it.
type Broker struct {
	URL      string
	SPIFFEID string
	wi       workloadidentity.Implementation
}

// For returns the cloudflare-sts broker for s, which needs both the
// cloudflareSTS extension and a workloadidentity facet.
func For(s modules.Service) (*Broker, error) {
	sts, ok := modules.Find[*CloudflareSTS](s.Facets)
	if !ok {
		return nil, fmt.Errorf("sets no cloudflareSTS, which its https, edge or an extension acts through")
	}
	wi, ok := workloadidentity.Of(s.Facets)
	if !ok {
		return nil, fmt.Errorf("sets no workloadidentity, which its https, edge or an extension acts through cloudflare-sts with")
	}
	return &Broker{URL: sts.URL, SPIFFEID: wi.ServiceID(s.Name), wi: wi}, nil
}

// Sidecar returns a sidecar of service, named <service>-<name>, running
// image, acting through the broker as <SPIFFEID>:<profile> with the
// service's JWT-SVIDs from the Workload API.
func (b *Broker) Sidecar(service, name, image, profile string) *pod.Container {
	api := b.wi.WorkloadAPI()
	return &pod.Container{
		Image:          image,
		AutoUpdate:     "registry",
		Name:           service + "-" + name,
		DropCapability: []string{"ALL"},
		Environment: []string{
			"BROKER_URL=" + b.URL,
			pod.QuoteEnv("PROFILE=" + b.SPIFFEID + ":" + profile),
			api.Env(),
		},
		Group:           "10001",
		NoNewPrivileges: true,
		User:            "10001",
		Volume:          []string{api.Volume},
	}
}
