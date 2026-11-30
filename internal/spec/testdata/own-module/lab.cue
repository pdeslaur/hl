// A spec in a CUE module of its own, importing hl's packages from the module
// embedded in hl.
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
)

hl.#Lab

hosts: pi: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: host: "pi.example.com"
	cert: domains: []
	modules: time: chrony.#Chrony & {servers: ["time.example.com"]}
}
