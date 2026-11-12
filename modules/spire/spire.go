// Package spire runs the SPIRE agent on a host. Its options are #Agent in
// spire.cue.
package spire

import (
	"embed"
	"fmt"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

const (
	owner = "root:root"
	unit  = "spire-agent.service"
	user  = "spire-agent"
	data  = "/var/lib/spire-agent"
	conf  = "/etc/spire-agent"
	bin   = "/usr/local/bin/spire-agent"
	// SocketDir holds the Workload API socket; sidecars mount it.
	SocketDir = "/run/spire/agent/public"
)

// Agent mirrors #Agent.
type Agent struct {
	UID         int             `json:"uid"`
	Release     bundle.Artifact `json:"release"`
	TrustDomain string          `json:"trustDomain"`
	Server      struct {
		Address string `json:"address"`
		Port    int    `json:"port"`
	} `json:"server"`
	TrustBundleURL string `json:"trustBundleURL"`
	X509Pop        struct {
		Certificate string         `json:"certificate"`
		Key         modules.Secret `json:"key"`
	} `json:"x509pop"`
	AvailabilityTarget string `json:"availabilityTarget"`
}

// Render adds the agent's user, binary, config, the host's x509pop certificate
// and key, and its systemd service, restarted when any of them changes.
// systemd creates the data directory and the socket's directory; the key,
// readable only by root, reaches the agent's user as a credential.
func (a *Agent) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("spire.agent doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	system := bundle.Manager{Init: bundle.Systemd}

	b.User(bundle.User{Name: user, UID: a.UID, GID: a.UID, Home: data, Shell: "/usr/sbin/nologin"})

	release := a.Release
	b.File(bundle.File{Path: bin, Owner: owner, Mode: 0o755, Unit: unit, Artifact: &release})

	b.Dir(bundle.Dir{Path: conf, Owner: owner, Mode: 0o755})
	b.File(bundle.File{Path: conf + "/x509pop.pem", Owner: owner, Mode: 0o644, Unit: unit,
		Parts: []bundle.Part{bundle.Text(a.X509Pop.Certificate)}})
	b.File(bundle.File{Path: conf + "/x509pop.key", Owner: owner, Mode: 0o600, Unit: unit,
		Parts: []bundle.Part{{Secret: &bundle.Secret{Ref: a.X509Pop.Key.Op}}, bundle.Text("\n")}})

	for _, f := range []struct {
		path, tmpl string
		reloads    *bundle.Manager
	}{
		{conf + "/agent.conf", "agent.conf.tmpl", nil},
		{"/etc/systemd/system/" + unit, "spire-agent.service.tmpl", &system},
	} {
		text, err := modules.Render(tmpl, f.tmpl, a)
		if err != nil {
			return err
		}
		b.File(bundle.File{Path: f.path, Owner: owner, Mode: 0o644, Unit: unit, Reloads: f.reloads,
			Parts: []bundle.Part{bundle.Text(text)}})
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})
	return nil
}
