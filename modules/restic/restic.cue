package restic

import "github.com/pdeslaur/hl/schema"

// #Backup backs the service up with restic every 6 hours: its named volumes,
// sidecars' included, and ~/.config, into its own repository,
// <repository>/<name>, with its own password, hex(HMAC-SHA256(password,
// name)). Only the service can decrypt its repository: a compromised service
// reads no other's backups. Without it, hl check and hl plan warn of the
// service's named volumes, and hl move refuses to leave them behind without
// --discard-data; false acknowledges that the service keeps no backups.
#Backup: false | {
	// Directory the service's user creates its repository in.
	repository: =~"^/"
	password:   schema.#Secret
	// Named volumes restic skips, such as downloads in progress.
	exclude: *[] | [...=~"^[a-z0-9-]+$"]
	// Copies the repository daily to the managed folder <name>/ of bucket,
	// with the same password, authenticating to Cloud Storage as
	// spiffe://<trust domain>/backup/<name> through workload identity
	// federation: spire.#Entries renders its registration entry. Forgets
	// old snapshots on every run, and prunes on Sundays.
	offsite?: {
		bucket: =~"^[a-z0-9][a-z0-9_.-]+$"
		// The workload identity provider, as credential configurations
		// name it: //iam.googleapis.com/projects/<number>/locations/...
		audience: =~"^//iam\\.googleapis\\.com/"
	}
	// Gatus receiving each backup's result as the external endpoint
	// backups_<name>. Every service on a host that sets it must agree: the
	// host's report units are shared.
	report?: {
		url:   =~"^https://"
		token: schema.#Secret
	}
}
