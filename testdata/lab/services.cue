package lab

// Single sign-on through PocketID, which accepts a service's JWT-SVID as its
// client's credential.
sso: {
	issuer: "https://id.example.com"
	kind:   "pocketid"
}

// What every service shares. hl.#Lab types each as hl.#Service, names it
// by its key and gives it its network's declaration.
services: [Name=string]: {
	// Every service backs up unless it declines with backup: false.
	backup: *{
		restic: {
			repository: nfs: {share: "backups", path: "services"}
			password: op: "op://Lab/Secrets/RESTIC_PASSWORD"
		}
	} | false
	cloudflareSTS: url: "https://cloudflare-sts.example.com"
	// SPIRE gives services their identities, and ghostunnel carries their
	// mTLS, from a mirror.
	workloadidentity?: spire: {}
	mtls?: ghostunnel: image: "mirror.example.com/ghostunnel:latest"
}

// Gatus receiving pi01's backup results. whoami sets none, leaving it to the
// other services on its host, which agree.
_report: {
	url: "https://status.example.com"
	token: op: "op://Lab/Secrets/Status/BACKUP_TOKEN"
}
for s in ["dns01proxy", "media", "site"] {services: (s): backup: restic: report: _report}
