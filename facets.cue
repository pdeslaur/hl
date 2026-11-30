package hl

import (
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/modules/edge/cloudflared"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/https/caddy"
	"github.com/pdeslaur/hl/modules/mesh"
	"github.com/pdeslaur/hl/modules/mesh/tailscale"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/mtls/ghostunnel"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// #Service is a service: service.#Service, its pod, and a field for each
// facet hl's modules register, its options.
#Service: {
	service.#Service
	backup?:           #Backup
	edge?:             #Edge
	https?:            #HTTPS
	mesh?:             #Mesh
	mtls?:             #MTLS
	workloadidentity?: #WorkloadIdentity

	// The core's fields the rules below read, in scope here.
	secrets?:    _
	smtp?:       _
	oidcRelay?:  _
	matrix?:     _
	containers?: _

	// What acts as the service's SPIFFE ID implies it: Caddy acting through
	// cloudflare-sts, or signing in with the service's JWT-SVID; cloudflared
	// fetching a tunnel's credentials; mTLS; derived secrets, which come
	// from the key broker as the service; and the smtp and OIDC relays.
	_derived: [
		for _, s in secrets if s.derive != _|_ {s},
		for _, s in secrets if s.parts != _|_ for p in s.parts if p.derive != _|_ {p},
	]
	if https.caddy.acme.dns.cloudflareSTS != _|_ || https.auth.clientAssertion != _|_ || edge.cloudflared.id != _|_ || matrix != _|_ || len(_derived) > 0 || smtp != _|_ || oidcRelay != _|_ {
		workloadidentity: {}
	}
	// Read only without matrix, which adds a call: a condition's inputs can't
	// change once read.
	if matrix == _|_ {
		if mtls != _|_ {workloadidentity: {}}
	}

	// The Matrix relay logs in through tuwunel-svid-sts, which it calls over
	// mTLS.
	if matrix != _|_ {
		mtls: calls: (matrix.sts.service): {}
		containers: relay: env: STS_URL: "http://\(matrix.sts.service):\(mtls.calls[matrix.sts.service].localPort)/"
	}
}

// Each facet is a concept, which one of several implementations carries
// out: its field holds the options every implementation shares, from the
// concept's package, and one key naming the implementation, holding its
// own, from the implementation's package. hl requires exactly one key:
// here, each is optional rather than a disjunct, so a spec can derive an
// implementation's options from another's, as wireguard's peers are,
// without CUE first choosing the disjunct. An implementation's key is
// quoted: a quoted label can't be referenced, so it doesn't hide the import
// of the same name.

#Backup: false | {backup.#Backup, "restic"?: restic.#Restic}

#Edge: {
	edge.#Edge
	"cloudflared"?: cloudflared.#Cloudflared
	"wireguard"?:   wireguard.#WireGuard
}

#HTTPS: {https.#HTTPS, "caddy"?: caddy.#Caddy}

#Mesh: {mesh.#Mesh, "tailscale"?: tailscale.#Tailscale}

#MTLS: {mtls.#MTLS, "ghostunnel"?: ghostunnel.#Ghostunnel}

#WorkloadIdentity: {workloadidentity.#WorkloadIdentity, "spire"?: spire.#Identity}
