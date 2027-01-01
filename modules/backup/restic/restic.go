// Package restic backs services up with restic: an implementation of the
// backup concept, backup.restic, and the host module providing restic and the
// units reporting each backup's result, which each backup asks its host for
// (modules.Needs).
package restic

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// reportEnv is the environment file the report units run with, holding the URL
// they report to.
const reportEnv = "/etc/restic-report-env"

// reportAuth is the file holding the header that authorizes the reports. Only
// root reads it, and systemd hands it to the report units as a credential: the
// backups, which run as the services' users, never see the token.
const reportAuth = "/etc/restic-report-auth"

// reportSucceeded and reportFailed are the template units reporting a restic
// run's result, without their .service suffix. Render names the unit files with
// them, and the backup and offsite units trigger them with the run's name, e.g.
// reportSucceeded + "seerr.service".
const (
	reportSucceeded = "restic-succeeded@"
	reportFailed    = "restic-failed@"
)

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Restic provides restic to the services that back up with it.
type Restic struct {
	// Report is where their backups report; nil reports nowhere.
	Report *Report
}

// Report is a Gatus instance receiving each backup's result as the external
// endpoint backups_<name>.
type Report struct {
	URL   string         `json:"url"`
	Token modules.Secret `json:"token"`
}

// Merge returns the module serving both backups: one reporting nowhere
// leaves it to the other, as the host's report units are shared.
func (r *Restic) Merge(other modules.Module) (modules.Module, error) {
	o := other.(*Restic)
	switch {
	case r.Report == nil:
		return o, nil
	case o.Report == nil || *r.Report == *o.Report:
		return r, nil
	}
	return nil, fmt.Errorf("they report their backups to different places, and share the host's report units")
}

// Render installs restic, which the services' backups run, so a host has it
// before its first service arrives, and adds the report units, with their
// environment and authorization files if they report anywhere.
func (r *Restic) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("restic")
	if r.Report != nil {
		b.Package("curl")
		b.File(bundle.File{Path: reportEnv, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
			bundle.Text("RESTIC_REPORT_URL=" + r.Report.URL + "\n"),
		}})
		b.File(bundle.File{Path: reportAuth, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
			bundle.Text("Authorization: Bearer "),
			{Secret: r.Report.Token.Bundle()},
			bundle.Text("\n"),
		}})
	}

	system := bundle.Manager{Init: bundle.Systemd}
	for _, report := range []struct {
		name    string
		success bool
	}{{reportSucceeded, true}, {reportFailed, false}} {
		data := map[string]any{"Success": report.success, "Report": r.Report != nil, "Env": reportEnv, "Auth": reportAuth}
		f := bundle.File{Path: "/etc/systemd/system/" + report.name + ".service", Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		if err := b.Template(f, tmpl, "report.service.tmpl", data); err != nil {
			return err
		}
	}
	return nil
}
