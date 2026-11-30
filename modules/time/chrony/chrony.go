// Package chrony sets a host's time with chrony. Its options are #Chrony in
// chrony.cue.
package chrony

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("time.chrony", func() any { return new(Chrony) })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Chrony mirrors #Chrony.
type Chrony struct {
	Servers []string `json:"servers"`
}

// Render installs chrony and writes its whole config, which replaces the
// distribution's, restarting it when it changes. On Ubuntu, installing chrony
// removes systemd-timesyncd.
func (c *Chrony) Render(h modules.Host, b *modules.Builder) error {
	var conf, unit string
	switch h.Platform.Packages {
	case bundle.Apt:
		conf, unit = "/etc/chrony/chrony.conf", "chrony.service"
	case bundle.Transactional:
		// Overrides /usr/etc/chrony.conf, the distribution's.
		conf, unit = "/etc/chrony.conf", "chronyd.service"
	default:
		return fmt.Errorf("chrony needs a package manager, which %s's platform doesn't have", h.Name)
	}
	b.Package("chrony")
	system := bundle.Manager{Init: bundle.Systemd}
	f := bundle.File{Path: conf, Owner: modules.RootOwner, Mode: 0o644, Unit: unit}
	if err := b.Template(f, tmpl, "chrony.conf.tmpl", c); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})
	return nil
}
