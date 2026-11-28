// Package registry lists every module hl knows, by the id an instance names
// in its `module` field. Each id matches the `module` value of the module's
// CUE definition.
package registry

import (
	"github.com/pdeslaur/home-infra/hl/modules"
	"github.com/pdeslaur/home-infra/hl/modules/chrony"
	"github.com/pdeslaur/home-infra/hl/modules/cockpit"
	"github.com/pdeslaur/home-infra/hl/modules/forwarder"
	"github.com/pdeslaur/home-infra/hl/modules/jetkvm"
	"github.com/pdeslaur/home-infra/hl/modules/journal"
	"github.com/pdeslaur/home-infra/hl/modules/lego"
	"github.com/pdeslaur/home-infra/hl/modules/netns"
	"github.com/pdeslaur/home-infra/hl/modules/netplan"
	"github.com/pdeslaur/home-infra/hl/modules/networkmanager"
	"github.com/pdeslaur/home-infra/hl/modules/nfs"
	"github.com/pdeslaur/home-infra/hl/modules/restic"
	"github.com/pdeslaur/home-infra/hl/modules/service"
	"github.com/pdeslaur/home-infra/hl/modules/spire"
	"github.com/pdeslaur/home-infra/hl/modules/sshd"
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
	"netns":            func() modules.Module { return new(netns.Netns) },
	"nfs":              func() modules.Module { return new(nfs.NFS) },
	"restic":           func() modules.Module { return new(restic.Restic) },
	"service":          func() modules.Module { return new(service.Service) },
	"spire.agent":      func() modules.Module { return new(spire.Agent) },
	"sshd":             func() modules.Module { return new(sshd.SSHD) },
}
