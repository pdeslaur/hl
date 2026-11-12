package lab

import (
	"list"

	"github.com/pdeslaur/home-infra/hl/modules/service"
)

_pocketid: issuer: "https://id.example.com"

services: [Name=string]: S=(service.#Service & {
	name: Name
	net:  networks[S.network]
	https?: dns01proxy: _acme.dns01proxy
	https?: auth?: issuer: _pocketid.issuer
	// The IDs of mTLS callers, and where callees are: their DHCP names.
	mtls?: allow: [for c in list.SortStrings(S.mtls.callers) {"spiffe://\(_spire.trustDomain)/svc/\(c)"}]
	calls: [Callee=string]: {
		address:  "\(Callee).example.com:\(services[Callee].mtls.port)"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/\(Callee)"
	}
})
