package restic

import "github.com/pdeslaur/home-infra/hl/schema"

// #Restic writes the environment the service module's backups read, and
// initializes the repository if it has none.
#Restic: {
	module:     "restic"
	repository: =~"^/"
	password:   schema.#Secret
	// Mount unit holding the repository, started before initializing it so
	// the repository isn't created on the mount point.
	mount?: =~"\\.mount$"
}
