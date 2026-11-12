package restic

import "github.com/pdeslaur/home-infra/hl/schema"

// #Restic adds the units reporting the result of each service's backup. The
// services' repositories and passwords are their own: #Service.backup.
#Restic: {
	module: "restic"
	// Gatus receiving each backup's result as the external endpoint
	// backups_<service>.
	report?: {
		url:   =~"^https://"
		token: schema.#Secret
	}
}
