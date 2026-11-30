// Package restic backs services up with restic: an implementation of the
// backup concept, backup.restic, and the host module providing restic and the
// units reporting each backup's result, which hl adds to hosts whose
// services back up (modules.Needs).
package restic

import (
	"embed"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

// Env is the environment file the report units run with. Only root reads it:
// the backups, which run as the services' users, never see the token.
const Env = "/etc/restic-report-env"

// Succeeded and Failed are templates of units reporting a restic run's
// result, instantiated with the run's name, e.g. Succeeded + "seerr.service".
const (
	Succeeded = "restic-succeeded@"
	Failed    = "restic-failed@"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Restic provides restic to the services that back up with it.
type Restic struct {
	// Report is where their backups report; nil reports nowhere.
	Report *modules.Report
}

// Render installs restic, which the services' backups run, so a host has it
// before its first service arrives, and adds the report units and their
// environment file if they report anywhere.
func (r *Restic) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("restic")
	if r.Report != nil {
		b.Package("curl")
		b.File(bundle.File{Path: Env, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
			bundle.Text("RESTIC_REPORT_URL=" + r.Report.URL + "\nRESTIC_REPORT_TOKEN="),
			{Secret: r.Report.Token.Bundle()},
			bundle.Text("\n"),
		}})
	}

	system := bundle.Manager{Init: bundle.Systemd}
	for _, report := range []struct {
		name    string
		success bool
	}{{Succeeded, true}, {Failed, false}} {
		data := map[string]any{"Success": report.success, "Report": r.Report != nil, "Env": Env}
		f := bundle.File{Path: "/etc/systemd/system/" + report.name + ".service", Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		if err := b.Template(f, tmpl, "report.service.tmpl", data); err != nil {
			return err
		}
	}
	return nil
}
