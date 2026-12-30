package restic

import (
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/schema"
)

// #Restic backs the service up with restic every 6 hours into its own
// repository, <repository>/<name>, with its own password,
// hex(HMAC-SHA256(password, name)): only the service can decrypt its
// repository, so a compromised service reads no other's backups. A
// service's backup.restic.
#Restic: {
	// Directory the service's user creates its repository in: a path, or a
	// directory of one of the lab's NAS shares, which the host mounts. Without
	// whitespace, quotes, backslashes or control characters, as it's written
	// to an environment file.
	repository: =~#"^/[^\s"'\\\p{Cc}]*$"# | {"nfs": nfs.#NFSPath & {path?: =~#"^[^\s"'\\\p{Cc}]+$"#}}
	password: schema.#Secret
	// Copies the repository daily to the managed folder <name>/ of bucket,
	// with the same password, authenticating to Cloud Storage as
	// spiffe://<trust domain>/backup/<name> through workload identity
	// federation: it exports its unit for spire.#Entries to register.
	// Forgets old snapshots on every run, and prunes on Sundays.
	offsite?: {
		bucket: =~"^[a-z0-9][a-z0-9_.-]+$"
		// The workload identity provider, as credential configurations
		// name it: //iam.googleapis.com/projects/<number>/locations/...
		audience: =~"^//iam\\.googleapis\\.com/[A-Za-z0-9._/-]+$"
	}
	if offsite != _|_ {
		#exports: schema.#Exports & {spiffe: units: offsite: {path: "backup", unit: "offsite.service"}}
	}
	if repository.nfs != _|_ {
		#exports: schema.#Exports & {nas: shares: backup: repository.nfs.share}
	}

	// Gatus receiving each backup's result as the external endpoint
	// backups_<name>. Every service on a host that sets it must agree: the
	// host's report units are shared.
	report?: {
		url:   =~#"^https://[^\s"'\\\p{Cc}]+$"#
		token: schema.#Secret
	}
}
