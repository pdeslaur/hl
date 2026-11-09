// Package lego obtains a certificate from Let's Encrypt through dns01proxy
// and renews it daily, from a BusyBox init script or a systemd timer. Its
// options are #Lego in lego.cue.
package lego

import (
	"embed"
	"fmt"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl isrg-roots.pem
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

const owner = "root:root"

// Lego mirrors #Lego.
type Lego struct {
	Home       string   `json:"home"`
	InitScript string   `json:"initScript"`
	Unit       string   `json:"unit"`
	Domains    []string `json:"domains"`
	Email      string   `json:"email"`
	DNS01Proxy struct {
		URL  string         `json:"url"`
		User string         `json:"user"`
		Key  modules.Secret `json:"key"`
	} `json:"dns01proxy"`
	Release    bundle.Artifact `json:"release"`
	DeployHook string          `json:"deployHook,omitempty"`
}

// Render adds the lego binary, its credentials and the renew script, run
// daily by a loop an init script starts or by a systemd timer. A change to
// any of them restarts the loop or the timer, which renews right away if the
// certificate is due.
func (l *Lego) Render(h modules.Host, b *modules.Builder) error {
	var unit string
	switch h.Platform.Init {
	case bundle.InitD:
		unit = l.InitScript
	case bundle.Systemd:
		unit = l.Unit + ".timer"
	default:
		return fmt.Errorf("lego doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}

	b.Dir(bundle.Dir{Path: l.Home + "/bin", Owner: owner, Mode: 0o700})

	release := l.Release
	b.File(bundle.File{Path: l.Home + "/bin/lego", Owner: owner, Mode: 0o755, Unit: unit, Artifact: &release})

	// The JetKVM has no CA bundle; Let's Encrypt and dns01proxy both chain to ISRG.
	roots, err := files.ReadFile("isrg-roots.pem")
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: l.Home + "/isrg-roots.pem", Owner: owner, Mode: 0o644, Unit: unit,
		Parts: []bundle.Part{bundle.Text(string(roots))}})

	b.File(bundle.File{Path: l.Home + "/httpreq.env", Owner: owner, Mode: 0o600, Unit: unit, Parts: []bundle.Part{
		bundle.Text(fmt.Sprintf("HTTPREQ_ENDPOINT=%s\nHTTPREQ_USERNAME=%s\nHTTPREQ_PASSWORD=", l.DNS01Proxy.URL, l.DNS01Proxy.User)),
		{Secret: &bundle.Secret{Ref: l.DNS01Proxy.Key.Op, Derive: l.DNS01Proxy.User}},
		bundle.Text("\n"),
	}})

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
		text, err := modules.Render(tmpl, s.tmpl, l)
		if err != nil {
			return err
		}
		b.File(bundle.File{Path: s.path, Owner: owner, Mode: s.mode, Unit: unit, Reloads: s.reloads,
			Parts: []bundle.Part{bundle.Text(text)}})
	}
	b.Unit(u)
	return nil
}
