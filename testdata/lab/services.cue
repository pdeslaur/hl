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
	keybroker: {
		url:      "https://spire-server.example.com:8443"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/spire-server"
	}
	cloudflareSTS: {
		url:      "https://cloudflare-sts.example.com"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/\(Name)"
	}
	https?: dns01proxy: _acme.dns01proxy
	https?: auth?: issuer: _pocketid.issuer
	// The IDs of mTLS callers, and where callees are: their DHCP names. A
	// caller reaches a callee on the callee's own port by default, and on its
	// health port if it is one of the health callers.
	mtls?: allow: [for c in list.SortStrings(S.mtls.callers) {"spiffe://\(_spire.trustDomain)/svc/\(c)"}]
	mtls?: health?: allow: [for c in list.SortStrings(S.mtls.health.callers) {"spiffe://\(_spire.trustDomain)/svc/\(c)"}]
	calls: [Callee=string]: {
		let m = services[Callee].mtls
		localPort: *m.target | int
		_port:     *m.port | int
		if m.health != _|_ if list.Contains(m.health.callers, Name) {
			_port: m.health.port
		}
		address:  "\(Callee).example.com:\(_port)"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/\(Callee)"
	}
})
