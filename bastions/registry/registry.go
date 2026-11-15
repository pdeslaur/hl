// Package registry lists every bastion provider hl knows, by the id a bastion
// names in its `provider` field. Each id matches the `provider` value of the
// provider's CUE definition.
package registry

import (
	"github.com/pdeslaur/home-infra/hl/bastions"
	"github.com/pdeslaur/home-infra/hl/bastions/oci"
)

// Bastions is every bastion provider hl knows.
var Bastions = bastions.Table{
	"oci": func() bastions.Bastion { return new(oci.Bastion) },
}
