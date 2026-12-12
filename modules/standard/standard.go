// Package standard imports the modules hl ships, each registering itself
// under its id: a host module's, <concept>.<implementation>, is its
// package's path under modules and the `module` value of its CUE
// definition; a facet's is service.<field>.
package standard

import (
	// Host modules.
	_ "github.com/pdeslaur/hl/modules/certs/lego"
	_ "github.com/pdeslaur/hl/modules/devices/jetkvm"
	_ "github.com/pdeslaur/hl/modules/gpu/udev"
	_ "github.com/pdeslaur/hl/modules/logs/journal"
	_ "github.com/pdeslaur/hl/modules/service"
	_ "github.com/pdeslaur/hl/modules/ssh/sshd"
	_ "github.com/pdeslaur/hl/modules/time/chrony"

	// Facets, the concepts, and their implementations, some of which also
	// register host modules, as edge.wireguard does its forwarder.
	_ "github.com/pdeslaur/hl/modules/backup"
	_ "github.com/pdeslaur/hl/modules/backup/restic"
	_ "github.com/pdeslaur/hl/modules/edge"
	_ "github.com/pdeslaur/hl/modules/edge/cloudflared"
	_ "github.com/pdeslaur/hl/modules/edge/wireguard"
	_ "github.com/pdeslaur/hl/modules/https"
	_ "github.com/pdeslaur/hl/modules/https/caddy"
	_ "github.com/pdeslaur/hl/modules/mesh"
	_ "github.com/pdeslaur/hl/modules/mesh/tailscale"
	_ "github.com/pdeslaur/hl/modules/mtls"
	_ "github.com/pdeslaur/hl/modules/mtls/ghostunnel"
	_ "github.com/pdeslaur/hl/modules/workloadidentity"
	_ "github.com/pdeslaur/hl/modules/workloadidentity/spire"

	// Capability providers, answering host needs (modules.Needs).
	_ "github.com/pdeslaur/hl/modules/network"
	_ "github.com/pdeslaur/hl/modules/network/netplan"
	_ "github.com/pdeslaur/hl/modules/network/networkmanager"
	_ "github.com/pdeslaur/hl/modules/service/netns"
	_ "github.com/pdeslaur/hl/modules/service/podman"
	_ "github.com/pdeslaur/hl/modules/storage/nfs"

	// Extensions, which add fields of their own to services.
	_ "github.com/pdeslaur/hl/modules/apparmor"
	_ "github.com/pdeslaur/hl/modules/cloudflarests"
	_ "github.com/pdeslaur/hl/modules/credentials"
	_ "github.com/pdeslaur/hl/modules/matrix"
	_ "github.com/pdeslaur/hl/modules/oidc"
	_ "github.com/pdeslaur/hl/modules/smtp"
)
