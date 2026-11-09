// Package restic sets up the repository the services back up to. Its
// options are #Restic in restic.cue.
package restic

import (
	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

// Env is the environment file restic runs with.
const Env = "/etc/restic-env"

// Restic mirrors #Restic.
type Restic struct {
	Repository string         `json:"repository"`
	Password   modules.Secret `json:"password"`
	Mount      string         `json:"mount,omitempty"`
}

// Render adds the environment file. When it changes, a trigger initializes
// the repository unless it has a config.
func (r *Restic) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("restic")
	initRepo := "set -e; "
	if r.Mount != "" {
		initRepo += "systemctl start " + r.Mount + "; "
	}
	initRepo += `set -a; . ` + Env + `; [ -e "$RESTIC_REPOSITORY/config" ] || restic init`
	b.File(bundle.File{Path: Env, Owner: "root:root", Mode: 0o600, Trigger: []string{"sh", "-c", initRepo}, Parts: []bundle.Part{
		bundle.Text("RESTIC_REPOSITORY=" + r.Repository + "\nRESTIC_PASSWORD="),
		{Secret: &bundle.Secret{Ref: r.Password.Op}},
		bundle.Text("\n"),
	}})
	return nil
}
