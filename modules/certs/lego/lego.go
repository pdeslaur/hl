// Package lego obtains a certificate from Let's Encrypt through a DNS
// provider and renews it daily, from a BusyBox init script or a systemd timer. Its
// options are #Lego in lego.cue.
package lego

import (
	"embed"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/dotenv"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs"
)

func init() {
	modules.Register("certs.lego", func() any { return new(Lego) })
}

//go:embed templates/*.tmpl isrg-roots.pem
var files embed.FS

var tmpl = modules.Templates(files)

// Lego mirrors #Lego.
type Lego struct {
	Home       string          `json:"home"`
	InitScript string          `json:"initScript"`
	Unit       string          `json:"unit"`
	Domains    []string        `json:"domains"`
	Email      string          `json:"email"`
	DNS        certs.ACMEDNS   `json:"dns"`
	Release    bundle.Artifact `json:"release"`
	DeployHook string          `json:"deployHook,omitempty"`
}

// The values #Lego accepts, checked again for a caller rendering without CUE.
var (
	pathRE     = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)
	dotsRE     = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
	domainRE   = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
	emailRE    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._%+-]*@[A-Za-z0-9][A-Za-z0-9.-]*$`)
	resolverRE = regexp.MustCompile(`^[A-Za-z0-9.:\[][A-Za-z0-9._:\[\]-]*$`)
)

// validate refuses the values #Lego does in the settings that scripts run as
// root and systemd units hold.
func (l *Lego) validate() error {
	validPath := func(p string) bool { return pathRE.MatchString(p) && !dotsRE.MatchString(p) }
	if !validPath(l.Home) {
		return fmt.Errorf("lego's home, %q, isn't a plain absolute path", l.Home)
	}
	if l.DeployHook != "" && !validPath(l.DeployHook) {
		return fmt.Errorf("lego's deployHook, %q, isn't a plain absolute path", l.DeployHook)
	}
	if len(l.Domains) == 0 {
		return fmt.Errorf("lego's domains are empty")
	}
	for _, d := range l.Domains {
		if !domainRE.MatchString(d) {
			return fmt.Errorf("lego's domains hold %q, which isn't a lowercase domain name", d)
		}
	}
	if !emailRE.MatchString(l.Email) {
		return fmt.Errorf("lego's email, %q, isn't a plain email address", l.Email)
	}
	for _, r := range l.DNS.Resolvers {
		if !resolverRE.MatchString(r) {
			return fmt.Errorf("lego's dns.resolvers hold %q, which isn't a nameserver's address", r)
		}
	}
	return nil
}

// Render adds the lego binary, its credentials and the renew script, run
// daily by a loop an init script starts or by a systemd timer. A change to
// any of them restarts the loop or the timer, which renews right away if the
// certificate is due.
func (l *Lego) Render(h modules.Host, b *modules.Builder) error {
	if err := l.validate(); err != nil {
		return err
	}

	var unit string
	switch h.Platform.Init {
	case bundle.InitD:
		unit = l.InitScript
	case bundle.Systemd:
		unit = l.Unit + ".timer"
	default:
		return fmt.Errorf("lego doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}

	// The loop's log is there, which only root may read.
	if h.Platform.Init == bundle.InitD {
		b.Dir(bundle.Dir{Path: l.Home, Owner: modules.RootOwner, Mode: 0o700})
	}
	b.Dir(bundle.Dir{Path: l.Home + "/bin", Owner: modules.RootOwner, Mode: 0o700})

	release := l.Release
	b.File(bundle.File{Path: l.Home + "/bin/lego", Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Artifact: &release})

	// A host without a package manager, the JetKVM, has no CA bundle: Let's
	// Encrypt, and the provider's endpoint, chain to ISRG.
	isrg := h.Platform.Packages == ""
	if isrg {
		roots, err := files.ReadFile("isrg-roots.pem")
		if err != nil {
			return err
		}
		b.File(bundle.File{Path: l.Home + "/isrg-roots.pem", Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
			Parts: []bundle.Part{bundle.Text(string(roots))}})
	}

	// The provider's credentials, lego reading its environment from a file,
	// quoted for its parser: a secret's value once it's resolved.
	d := l.DNS
	switch {
	case d.CloudflareSTS != nil:
		return fmt.Errorf("lego can't act through cloudflare-sts yet: use cloudflare or generic")
	case d.PropagationTimeout != "":
		return fmt.Errorf("lego takes dns.propagationDelay, not dns.propagationTimeout")
	case d.Generic != nil && len(d.Generic.Options) > 0:
		return fmt.Errorf("lego configures dns.generic by its env alone, not options")
	}
	var provider string
	var env []bundle.Part
	switch {
	case d.Cloudflare != nil:
		provider = "cloudflare"
		token := d.Cloudflare.Token.Bundle()
		token.Dotenv = true
		env = []bundle.Part{bundle.Text("CLOUDFLARE_DNS_API_TOKEN="), {Secret: token}, bundle.Text("\n")}
	case d.Generic != nil:
		provider = d.Generic.Provider
		for _, name := range slices.Sorted(maps.Keys(d.Generic.Env)) {
			v := d.Generic.Env[name].Part()
			if v.Secret != nil {
				v.Secret.Dotenv = true
			} else {
				var err error
				if v.Text, err = dotenv.Quote(v.Text); err != nil {
					return fmt.Errorf("dns.generic.env.%s: %w", name, err)
				}
			}
			env = append(env, bundle.Text(name+"="), v, bundle.Text("\n"))
		}
	default:
		return fmt.Errorf("lego answers DNS-01 challenges through cloudflare or a generic provider")
	}
	b.File(bundle.File{Path: l.Home + "/dns.env", Owner: modules.RootOwner, Mode: 0o600, Unit: unit, Parts: env})
	data := struct {
		*Lego
		Provider  string
		ISRGRoots bool
	}{l, provider, isrg}

	type script struct {
		path, tmpl string
		mode       bundle.Mode
		reloads    *bundle.Manager
	}
	scripts := []script{{l.Home + "/renew", "renew.tmpl", 0o755, nil}}
	var u bundle.Unit
	if h.Platform.Init == bundle.InitD {
		scripts = append(scripts,
			script{l.Home + "/renew-loop", "renew-loop.tmpl", 0o755, nil},
			script{bundle.InitDDir + "/" + l.InitScript, "S99lego-renew.tmpl", 0o755, nil})
		u = bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: unit, OnChange: bundle.Restart}
	} else {
		system := bundle.Manager{Init: bundle.Systemd}
		scripts = append(scripts,
			script{"/etc/systemd/system/" + l.Unit + ".service", "lego-renew.service.tmpl", 0o644, &system},
			script{"/etc/systemd/system/" + unit, "lego-renew.timer.tmpl", 0o644, &system})
		u = bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true}
	}
	for _, s := range scripts {
		f := bundle.File{Path: s.path, Owner: modules.RootOwner, Mode: s.mode, Unit: unit, Reloads: s.reloads}
		if err := b.Template(f, tmpl, s.tmpl, data); err != nil {
			return err
		}
	}
	b.Unit(u)
	return nil
}
