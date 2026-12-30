package compile

import (
	"encoding/json"
	"fmt"

	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/spec"
)

// checkAgentCertificates refuses hosts' certificates the SPIRE server can't
// list as trusted, current or next, whether hl host devid wrote them or the
// spec sets them. spec.Load doesn't check them: hl host devid --replace, which
// replaces a refused one, loads the spec first.
func checkAgentCertificates(s *spec.Spec) error {
	type certificate struct {
		Certificate string `json:"certificate"`
	}
	for _, host := range s.HostNames() {
		raw := s.Hosts[host].Identity
		if len(raw) == 0 {
			continue
		}
		var id struct {
			DevID   *certificate `json:"devid"`
			X509Pop *certificate `json:"x509pop"`
			Next    *certificate `json:"next"`
		}
		if err := json.Unmarshal(raw, &id); err != nil {
			return fmt.Errorf("host %s: identity: %w", host, err)
		}
		for _, c := range []struct {
			field, flags string
			cert         *certificate
		}{
			{"devid", "--replace", id.DevID},
			{"x509pop", "--replace", id.X509Pop},
			{"next", "--next --replace", id.Next},
		} {
			if c.cert == nil {
				continue
			}
			if _, err := devid.ParseLeaf([]byte(c.cert.Certificate)); err != nil {
				return fmt.Errorf("host %s: identity.%s: %w: replace it with hl host devid %s %s", host, c.field, err, c.flags, host)
			}
		}
	}
	return nil
}
