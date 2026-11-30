// Package standard lists the modules hl ships, by the id an instance names
// in its `module` field: <concept>.<implementation>, its package's path
// under modules. Each id matches the `module` value of the module's CUE
// definition.
package standard

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs/lego"
	"github.com/pdeslaur/hl/modules/devices/jetkvm"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
	"github.com/pdeslaur/hl/modules/logs/journal"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"

	// Facets, the concepts, and their implementations, which register
	// themselves.
	_ "github.com/pdeslaur/hl/modules/backup"
	_ "github.com/pdeslaur/hl/modules/backup/restic"
	_ "github.com/pdeslaur/hl/modules/edge"
	_ "github.com/pdeslaur/hl/modules/edge/cloudflared"
	_ "github.com/pdeslaur/hl/modules/https"
	_ "github.com/pdeslaur/hl/modules/https/caddy"
	_ "github.com/pdeslaur/hl/modules/mesh"
	_ "github.com/pdeslaur/hl/modules/mesh/tailscale"
	_ "github.com/pdeslaur/hl/modules/mtls"
	_ "github.com/pdeslaur/hl/modules/mtls/ghostunnel"
	_ "github.com/pdeslaur/hl/modules/workloadidentity"

	// Extensions, which add fields of their own to services.
	_ "github.com/pdeslaur/hl/modules/apparmor"
	_ "github.com/pdeslaur/hl/modules/credentials"
	_ "github.com/pdeslaur/hl/modules/matrix"
	_ "github.com/pdeslaur/hl/modules/oidc"
	_ "github.com/pdeslaur/hl/modules/smtp"
)

// Modules is every host module hl ships.
var Modules = modules.Table{
	"certs.lego":                   func() modules.Module { return new(lego.Lego) },
	"devices.jetkvm.blockHTTP":     func() modules.Module { return new(jetkvm.BlockHTTP) },
	"devices.jetkvm.tls":           func() modules.Module { return new(jetkvm.TLS) },
	"edge.wireguard.forwarder":     func() modules.Module { return new(wireguard.Forwarder) },
	"logs.journal":                 func() modules.Module { return new(journal.Upload) },
	"network.netplan":              func() modules.Module { return new(netplan.Netplan) },
	"network.networkmanager":       func() modules.Module { return new(networkmanager.NetworkManager) },
	"service":                      func() modules.Module { return new(service.Service) },
	"ssh.sshd":                     func() modules.Module { return new(sshd.SSHD) },
	"storage.nfs":                  func() modules.Module { return new(nfs.NFS) },
	"time.chrony":                  func() modules.Module { return new(chrony.Chrony) },
	"workloadidentity.spire.agent": func() modules.Module { return new(spire.Agent) },
}
