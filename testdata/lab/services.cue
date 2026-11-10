package lab

import "github.com/pdeslaur/home-infra/hl/modules/service"

_pocketid: issuer: "https://id.example.com"

services: [Name=string]: S=(service.#Service & {
	name: Name
	net:  networks[S.network]
	https?: dns01proxy: _acme.dns01proxy
	https?: auth?: issuer: _pocketid.issuer
})
