// Package journal sends a host's journal to a server. Its options are
// #Upload in journal.cue.
package journal

import (
	"embed"
	"fmt"
	"path"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
	"github.com/pdeslaur/home-infra/hl/modules/spire"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// restart is the timer's oneshot, restarting the upload with a fresh SVID.
const restart = "journal-upload-restart"

// Upload mirrors #Upload.
type Upload struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Unit string `json:"unit"`
}

// Render installs systemd-journal-upload and a drop-in for its unit that
// fetches the unit's SVID before each start and authenticates with it, and
// a timer restarting it every 12 hours. A changed drop-in restarts it, which
// resumes from its saved cursor.
func (u *Upload) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("journal.upload doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	system := bundle.Manager{Init: bundle.Systemd}
	b.Package("systemd-journal-remote")

	dropIn := "/etc/systemd/system/" + u.Unit + ".d/hl.conf"
	b.Dir(bundle.Dir{Path: "/etc/systemd/system/" + u.Unit + ".d", Owner: modules.RootOwner, Mode: 0o755})
	data := map[string]string{"Agent": spire.Bin, "Socket": spire.Socket, "URL": u.URL, "Unit": u.Unit}
	if err := b.Template(bundle.File{Path: dropIn, Owner: modules.RootOwner, Mode: 0o644, Unit: u.Unit, Reloads: &system},
		tmpl, "upload.conf.tmpl", data); err != nil {
		return err
	}
	// A changed oneshot is only reloaded: running it would restart the upload.
	for _, f := range []bundle.File{
		{Path: "/etc/systemd/system/" + restart + ".service"},
		{Path: "/etc/systemd/system/" + restart + ".timer", Unit: restart + ".timer"},
	} {
		f.Owner, f.Mode, f.Reloads = modules.RootOwner, 0o644, &system
		if err := b.Template(f, tmpl, path.Base(f.Path)+".tmpl", data); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: u.Unit, OnChange: bundle.Restart, Enable: true})
	b.Unit(bundle.Unit{Manager: system, Name: restart + ".timer", OnChange: bundle.Start, Enable: true})
	return nil
}
