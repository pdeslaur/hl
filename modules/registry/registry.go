// Package registry lists every module hl knows, by the id an instance names
// in its `module` field. Each id matches the `module` value of the module's
// CUE definition.
package registry

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/chrony"
	"github.com/pdeslaur/hl/modules/cockpit"
	"github.com/pdeslaur/hl/modules/forwarder"
	"github.com/pdeslaur/hl/modules/jetkvm"
	"github.com/pdeslaur/hl/modules/journal"
	"github.com/pdeslaur/hl/modules/lego"
	"github.com/pdeslaur/hl/modules/netplan"
	"github.com/pdeslaur/hl/modules/networkmanager"
	"github.com/pdeslaur/hl/modules/nfs"
	"github.com/pdeslaur/hl/modules/service"
	"github.com/pdeslaur/hl/modules/spire"
	"github.com/pdeslaur/hl/modules/sshd"

	// Facets, the concepts, and their implementations, which register
	// themselves.
	_ "github.com/pdeslaur/hl/modules/backup"
	_ "github.com/pdeslaur/hl/modules/caddy"
	_ "github.com/pdeslaur/hl/modules/cloudflared"
	_ "github.com/pdeslaur/hl/modules/edge"
	_ "github.com/pdeslaur/hl/modules/https"
	_ "github.com/pdeslaur/hl/modules/mesh"
	_ "github.com/pdeslaur/hl/modules/restic"
	_ "github.com/pdeslaur/hl/modules/tailscale"
	_ "github.com/pdeslaur/hl/modules/wireguard"
)

// Modules is every module hl knows.
var Modules = modules.Table{
	"chrony":           func() modules.Module { return new(chrony.Chrony) },
	"lego":             func() modules.Module { return new(lego.Lego) },
	"cockpit.tls":      func() modules.Module { return new(cockpit.TLS) },
	"forwarder":        func() modules.Module { return new(forwarder.Forwarder) },
	"jetkvm.tls":       func() modules.Module { return new(jetkvm.TLS) },
	"jetkvm.blockHTTP": func() modules.Module { return new(jetkvm.BlockHTTP) },
	"journal.upload":   func() modules.Module { return new(journal.Upload) },
	"netplan":          func() modules.Module { return new(netplan.Netplan) },
	"networkmanager":   func() modules.Module { return new(networkmanager.NetworkManager) },
	"nfs":              func() modules.Module { return new(nfs.NFS) },
	"service":          func() modules.Module { return new(service.Service) },
	"spire.agent":      func() modules.Module { return new(spire.Agent) },
	"sshd":             func() modules.Module { return new(sshd.SSHD) },
}
