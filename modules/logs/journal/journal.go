// Package journal sends a host's journal to a server. Its options are
// #Upload in journal.cue.
package journal

import (
	"embed"
	"fmt"
	"net/url"
	"path"
	"strconv"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
)

func init() {
	modules.Register("logs.journal", func() any { return new(Upload) })
}

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// restart is the timer's oneshot, restarting the upload with a fresh SVID.
const restart = "journal-upload-restart"

// SELinuxModule labels the server's port for journal-upload, on a host
// enforcing SELinux; semodule names the module after the file.
const SELinuxModule = "/usr/local/share/journal-upload/hl-journal-upload.cil"

// svidDir holds the SVID the unit fetches, its RuntimeDirectory.
const svidDir = "/run/journal-upload"

// Upload mirrors #Upload.
type Upload struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Unit string `json:"unit"`
}

// Needs asks for the SPIRE agent, which gives the upload unit its SVID.
func (u *Upload) Needs() modules.Needs { return modules.Needs{SPIFFE: true} }

// Render installs systemd-journal-upload and a drop-in for its unit that
// fetches the unit's SVID before each start and authenticates with it, and
// a timer restarting it every 12 hours. A changed drop-in restarts it, which
// resumes from its saved cursor.
// On a host enforcing SELinux, it also installs a policy module labeling the server's port
// as journal-remote's, the one port the policy lets journal-upload reach,
// and the SVID's directory as its state, which it may read.
func (u *Upload) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("logs.journal doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	system := bundle.Manager{Init: bundle.Systemd}
	b.Package("systemd-journal-remote")
	if h.Platform.LSM == bundle.SELinux {
		if err := u.selinux(b); err != nil {
			return err
		}
	}

	agent, err := workloadidentity.Host()
	if err != nil {
		return err
	}
	dropIn := "/etc/systemd/system/" + u.Unit + ".d/hl.conf"
	b.Dir(bundle.Dir{Path: "/etc/systemd/system/" + u.Unit + ".d", Owner: modules.RootOwner, Mode: 0o755})
	data := map[string]string{
		"AgentUnit":        agent.Unit(),
		"FetchX509":        agent.FetchX509(svidDir),
		"URL":              u.URL,
		"Unit":             u.Unit,
		"Dir":              svidDir,
		"RuntimeDirectory": path.Base(svidDir),
	}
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

// selinux adds the policy module labeling url's port, which must be named and
// unprivileged: relabeling a well-known port, such as 443, would change what
// other domains may reach.
func (u *Upload) selinux(b *modules.Builder) error {
	parsed, err := url.Parse(u.URL)
	if err != nil {
		return fmt.Errorf("logs.journal: %w", err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1024 {
		return fmt.Errorf("logs.journal: with selinux, url must name a port of 1024 or above, which %s doesn't", u.URL)
	}
	b.Dir(bundle.Dir{Path: path.Dir(SELinuxModule), Owner: modules.RootOwner, Mode: 0o755})
	return b.Template(bundle.File{Path: SELinuxModule, Owner: modules.RootOwner, Mode: 0o644,
		Trigger: []string{"semodule", "-i", SELinuxModule}},
		tmpl, "hl-journal-upload.cil.tmpl", map[string]any{"Port": port, "Dir": svidDir})
}
