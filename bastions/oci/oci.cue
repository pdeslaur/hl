package oci

import "github.com/pdeslaur/home-infra/hl/schema"

// #Bastion is an OCI Bastion whose subnet reaches the host: hl opens
// port-forwarding sessions on it to the host's ssh.host, port 22, named "hl",
// and reuses them while they last. It signs with the session token of a
// ~/.oci/config profile, which `oci session authenticate` writes.
#Bastion: schema.#Bastion & {
	provider: "oci"
	id:       =~"^ocid1\\.bastion\\."
	// The bastion's region, e.g. us-phoenix-1: its API's and its SSH host's.
	region:  =~"^[a-z]+-[a-z]+-[0-9]+$"
	profile: *"DEFAULT" | string
}
