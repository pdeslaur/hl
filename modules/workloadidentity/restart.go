package workloadidentity

import (
	"embed"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// RestartTimer adds <name>-restart.timer, whose oneshot restarts a host's
// systemd unit every 12 hours, well within the SVID's lifetime: for a unit
// that fetches its SVID only before it starts. Call it after adding unit, as
// the agent runs a bundle's units in order.
func RestartTimer(b *modules.Builder, name, unit string) error {
	system := bundle.Manager{Init: bundle.Systemd}
	restart := name + "-restart"
	data := map[string]string{"Name": name, "Unit": unit}
	// A changed oneshot is only reloaded: running it would restart unit.
	service := bundle.File{Path: "/etc/systemd/system/" + restart + ".service", Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
	if err := b.Template(service, tmpl, "restart.service.tmpl", data); err != nil {
		return err
	}
	timer := bundle.File{Path: "/etc/systemd/system/" + restart + ".timer", Owner: modules.RootOwner, Mode: 0o644, Unit: restart + ".timer", Reloads: &system}
	if err := b.Template(timer, tmpl, "restart.timer.tmpl", data); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: restart + ".timer", OnChange: bundle.Start, Enable: true})
	return nil
}
