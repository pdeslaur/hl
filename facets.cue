package hl

import (
	"github.com/pdeslaur/hl/modules/apparmor"
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/cloudflarests"
	"github.com/pdeslaur/hl/modules/credentials"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/modules/edge/cloudflared"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/https/caddy"
	"github.com/pdeslaur/hl/modules/matrix"
	"github.com/pdeslaur/hl/modules/mesh"
	"github.com/pdeslaur/hl/modules/mesh/tailscale"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/mtls/ghostunnel"
	"github.com/pdeslaur/hl/modules/oidc"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/smtp"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// #FacetFields are the fields of #Service that facets and extensions add,
// which hl.#Lab looks into for what they export (schema.#Exports). A test
// keeps it in step with the facets hl registers.
#FacetFields: ["apparmor", "backup", "cloudflareSTS", "credentials", "edge", "https", "matrix", "mesh", "mtls", "oidc", "smtp", "workloadidentity"]

// #Service is a service: service.#Service, its pod; a field for each facet
// hl's modules register, its options; and the fields extensions add.
#Service: {
	service.#Service
	apparmor.#Extension
	cloudflarests.#Extension
	credentials.#Extension
	matrix.#Extension
	oidc.#Extension
	smtp.#Extension
	backup?:           #Backup
	edge?:             #Edge
	https?:            #HTTPS
	mesh?:             #Mesh
	mtls?:             #MTLS
	workloadidentity?: #WorkloadIdentity

	// The core's fields the rules below read, in scope here.
	secrets?: _

	// What acts as the service's SPIFFE ID implies it: Caddy acting through
	// cloudflare-sts, or signing in with the service's JWT-SVID; cloudflared
	// fetching a tunnel's credentials; mTLS; and derived secrets, which come
	// from the key broker as the service. Extensions imply it themselves.
	_derived: [
		for _, s in secrets if s.derive != _|_ {s},
		for _, s in secrets if s.parts != _|_ for p in s.parts if p.derive != _|_ {p},
	]
	if https.caddy.acme.dns.cloudflareSTS != _|_ || https.auth.clientAssertion != _|_ || edge.cloudflared.id != _|_ || len(_derived) > 0 {
		workloadidentity: {}
	}
	if mtls != _|_ {workloadidentity: {}}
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
