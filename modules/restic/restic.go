// Package restic sets up the repository the services back up to, the units
// reporting their results, and optionally the nightly prune. Its options are
// #Restic in restic.cue.
package restic

import (
	"embed"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

// Env is the environment file restic runs with.
const Env = "/etc/restic-env"

// Succeeded and Failed are templates of units reporting a restic run's
// result, instantiated with the run's name, e.g. Succeeded + "seerr.service".
const (
	Succeeded = "restic-succeeded@"
	Failed    = "restic-failed@"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

// Restic mirrors #Restic.
type Restic struct {
	Repository string         `json:"repository"`
	Password   modules.Secret `json:"password"`
	Mount      string         `json:"mount,omitempty"`
	Prune      bool           `json:"prune"`
	Report     *Report        `json:"report,omitempty"`
}

// Report is where restic runs report their results.
type Report struct {
	URL   string         `json:"url"`
	Token modules.Secret `json:"token"`
}

// Render adds the environment file and the report units, and the prune's
// units if this host prunes. When the environment file changes, a trigger
// initializes the repository unless it has a config.
func (r *Restic) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("restic")
	initRepo := "set -e; "
	if r.Mount != "" {
		initRepo += "systemctl start " + r.Mount + "; "
	}
	initRepo += `set -a; . ` + Env + `; [ -e "$RESTIC_REPOSITORY/config" ] || restic init`
	env := []bundle.Part{
		bundle.Text("RESTIC_REPOSITORY=" + r.Repository + "\nRESTIC_PASSWORD="),
		{Secret: &bundle.Secret{Ref: r.Password.Op}},
		bundle.Text("\n"),
	}
	if r.Report != nil {
		b.Package("curl")
		env = append(env,
			bundle.Text("RESTIC_REPORT_URL="+r.Report.URL+"\nRESTIC_REPORT_TOKEN="),
			bundle.Part{Secret: &bundle.Secret{Ref: r.Report.Token.Op}},
			bundle.Text("\n"))
	}
	b.File(bundle.File{Path: Env, Owner: "root:root", Mode: 0o600, Trigger: []string{"sh", "-c", initRepo}, Parts: env})

	system := bundle.Manager{Init: bundle.Systemd}
	unit := func(name, tmplName string, data any) error {
		text, err := modules.Render(tmpl, tmplName, data)
		if err != nil {
			return err
		}
		b.File(bundle.File{Path: "/etc/systemd/system/" + name, Owner: "root:root", Mode: 0o644, Reloads: &system,
			Parts: []bundle.Part{bundle.Text(text)}})
		return nil
	}
	for _, report := range []struct {
		name    string
		success bool
	}{{Succeeded, true}, {Failed, false}} {
		data := map[string]any{"Success": report.success, "Report": r.Report != nil, "Env": Env}
		if err := unit(report.name+".service", "report.service.tmpl", data); err != nil {
			return err
		}
	}

	if r.Prune {
		data := map[string]string{"Mount": r.Mount, "Env": Env, "Succeeded": Succeeded, "Failed": Failed}
		if err := unit("restic-prune.service", "prune.service.tmpl", data); err != nil {
			return err
		}
		if err := unit("restic-prune.timer", "prune.timer.tmpl", data); err != nil {
			return err
		}
		b.Unit(bundle.Unit{Manager: system, Name: "restic-prune.timer", OnChange: bundle.Start, Enable: true})
	}
	return nil
}
