// Package smtp extends a service with an smtp field, sending its app's
// email through cloudflare-sts from an smtp-relay sidecar.
package smtp

import (
	"fmt"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.smtp", func() any { return new(SMTP) })
}

// SMTP mirrors #SMTP, a service's smtp field.
type SMTP struct {
	Image string `json:"image"`
}

// Extend adds the relay, the container smtp, acting through the service's
// cloudflare-sts as its <spiffeID>:email profile.
func (m *SMTP) Extend(s modules.Service, p *pod.Pod, _ *modules.Builder) error {
	sts, err := s.Broker()
	if err != nil {
		return err
	}
	wi, ok := workloadidentity.Of(s.Facets)
	if !ok {
		return fmt.Errorf("sets no workloadidentity, which its smtp acts through cloudflare-sts with")
	}
	c := workloadidentity.BrokerSidecar(wi, s.Name, "smtp", m.Image, sts.URL, sts.SPIFFEID+":email")
	if p.Container(c.Name) != nil {
		return fmt.Errorf("container smtp has the name of the SMTP relay")
	}
	p.Add(c)
	return nil
}
