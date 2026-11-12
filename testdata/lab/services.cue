package lab

import (
	"list"

	"github.com/pdeslaur/home-infra/hl/modules/service"
)

_pocketid: issuer: "https://id.example.com"

services: [Name=string]: S=(service.#Service & {
	name: Name
	net:  networks[S.network]
	backup: {
		repository: "/mnt/nas/backups/services"
		password: op: "RESTIC_PASSWORD"
	}
	https?: dns01proxy: _acme.dns01proxy
	https?: auth?: issuer: _pocketid.issuer
	// The IDs of mTLS callers, and where callees are: their DHCP names. A
	// caller reaches a callee on the callee's own port by default.
	mtls?: allow: [for c in list.SortStrings(S.mtls.callers) {"spiffe://\(_spire.trustDomain)/svc/\(c)"}]
	calls: [Callee=string]: {
		localPort: *services[Callee].mtls.target | int
		address:   "\(Callee).example.com:\(services[Callee].mtls.port)"
		spiffeID:  "spiffe://\(_spire.trustDomain)/svc/\(Callee)"
	}
})
