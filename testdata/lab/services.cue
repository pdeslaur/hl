package lab

_pocketid: issuer: "https://id.example.com"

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
	keybroker: {
		url:      "https://spire-server.example.com:8443"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/spire-server"
	}
	cloudflareSTS: {
		url:      "https://cloudflare-sts.example.com"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/\(Name)"
	}
	https?: auth?: issuer: _pocketid.issuer
	// SPIRE gives services their identities, and ghostunnel carries their
	// mTLS, from a mirror.
	workloadidentity?: spire: {}
	mtls?: ghostunnel: image: "mirror.example.com/ghostunnel:latest"
	// The IDs of mTLS callers that are services, and where callees are:
	// their DHCP names. A caller reaches a callee on the callee's own port,
	// or on its own if the callee limits it to get or requests. A caller
	// that's a host's unit sets its own ID.
	mtls?: callers?: [C=string]: {
		if hosts[C] == _|_ {id: "spiffe://\(_spire.trustDomain)/svc/\(C)"}
	}
	mtls?: calls?: [Callee=string]: {
		let m = services[Callee].mtls

		// The target the callee forwards to, the caller's own if it sets one.
		if m.callers[Name].target != _|_ {
			localPort: *m.callers[Name].target | int
		}
		if m.callers[Name].target == _|_ {
			localPort: *m.target | int
		}
		_port: int
		if m.callers[Name].port != _|_ {
			_port: m.callers[Name].port
		}
		if m.callers[Name].port == _|_ {
			_port: m.port
		}
		address:  "\(Callee).example.com:\(_port)"
		spiffeID: "spiffe://\(_spire.trustDomain)/svc/\(Callee)"
	}
}

// Gatus receiving pi01's backup results. whoami sets none, leaving it to the
// other services on its host, which agree.
_report: {
	url: "https://status.example.com"
	token: op: "op://Lab/Secrets/Status/BACKUP_TOKEN"
}
for s in ["dns01proxy", "media", "site"] {services: (s): backup: restic: report: _report}
