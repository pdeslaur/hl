package hlet

import (
	"embed"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Snapshot is where hl-snapshot.service writes the host's snapshot, which
// hlet reads.
const Snapshot = "/run/hlet/snapshot.json"

// Host is hlet's end on a host with services, which each service's hlet asks
// for: hl-snapshot.service, writing the snapshot from a timer every minute.
type Host struct{}

// Needs asks for hlet on the service's host.
func (h *HLet) Needs() modules.Needs {
	return modules.Needs{Modules: []modules.HostModule{{Name: "hlet", Module: &Host{}}}}
}

// Render adds hl-snapshot.service, running the agent through the link hl
// keeps to it, and its timer, which starts it a minute after boot, or at
// once on a host already up, then a minute after each run.
func (h *Host) Render(host modules.Host, b *modules.Builder) error {
	system := bundle.Manager{Init: bundle.Systemd}
	data := map[string]string{
		"Agent":    host.Platform.AgentLink(),
		"State":    host.Platform.StateDir,
		"Snapshot": Snapshot,
	}
	service := bundle.File{Path: "/etc/systemd/system/hl-snapshot.service", Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
	if err := b.Template(service, tmpl, "hl-snapshot.service.tmpl", data); err != nil {
		return err
	}
	timer := bundle.File{Path: "/etc/systemd/system/hl-snapshot.timer", Owner: modules.RootOwner, Mode: 0o644, Unit: "hl-snapshot.timer", Reloads: &system}
	if err := b.Template(timer, tmpl, "hl-snapshot.timer.tmpl", nil); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: "hl-snapshot.timer", OnChange: bundle.Restart, Enable: true})
	return nil
}
