// Package restic adds the units reporting the result of each service's
// backup. Its options are #Restic in restic.cue.
package restic

import (
	"embed"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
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

// Restic mirrors #Restic.
type Restic struct {
	Report *Report `json:"report,omitempty"`
}

// Report is where restic runs report their results.
type Report struct {
	URL   string         `json:"url"`
	Token modules.Secret `json:"token"`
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
			{Secret: &bundle.Secret{Ref: r.Report.Token.Op}},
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
