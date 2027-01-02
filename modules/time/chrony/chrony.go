// Package chrony sets a host's time with chrony. Its options are #Chrony in
// chrony.cue.
package chrony

import (
	"embed"
	"fmt"
	"regexp"

	"github.com/pdeslaur/hl/bundle"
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

// serverRE is the pattern #Chrony sets for a server, checked again for a spec
// or a caller that doesn't use #Chrony.
var serverRE = regexp.MustCompile(`^[a-z0-9.-]+$`)

// validate checks that there is a server, and that none adds settings to
// chrony's config.
func (c *Chrony) validate() error {
	if len(c.Servers) == 0 {
		return fmt.Errorf("chrony's servers are empty")
	}
	for _, s := range c.Servers {
		if !serverRE.MatchString(s) {
			return fmt.Errorf("chrony's servers hold %q, which isn't a lowercase hostname or address", s)
		}
	}
	return nil
}

// Render installs chrony and writes its whole config, which replaces the
// distribution's, restarting it when it changes. On Ubuntu, installing chrony
// removes systemd-timesyncd.
func (c *Chrony) Render(h modules.Host, b *modules.Builder) error {
	if err := c.validate(); err != nil {
		return err
	}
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
