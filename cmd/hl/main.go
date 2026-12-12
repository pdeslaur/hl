// Command hl deploys the homelab described by the CUE spec in $HL_SPEC, by
// default the working directory.
package main

import (
	_ "github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/cli"
	_ "github.com/pdeslaur/hl/modules/standard"
)

func main() { cli.Main() }
