// Package spire runs the SPIRE agent on a host. Its options are #Agent in
// spire.cue.
package spire

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

const (
	unit = "spire-agent.service"
	user = "spire-agent"
	data = "/var/lib/spire-agent"
	conf = "/etc/spire-agent"
	bin  = "/usr/local/bin/spire-agent"
	// SocketDir holds the Workload API socket; sidecars mount it.
	SocketDir = "/run/spire/agent/public"
	// GCPSVID prints a JWT-SVID for the audience it is given, as Google's
	// executable-sourced credentials expect.
	GCPSVID = "/usr/local/libexec/spire/gcp-svid"
	// JWTSVID writes a JWT-SVID for the audience it is given to a file.
	JWTSVID = "/usr/local/libexec/spire/jwt-svid"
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
	X509Pop        *struct {
		Certificate string         `json:"certificate"`
		Key         modules.Secret `json:"key"`
	} `json:"x509pop"`
	TPMDevID *struct {
		Certificate string `json:"certificate"`
		Public      []byte `json:"public"`
		Private     []byte `json:"private"`
	} `json:"tpmDevID"`
	AvailabilityTarget string `json:"availabilityTarget"`
}

// Render adds the agent's user, binary, config, the host's identity and its
// systemd service, restarted when any of them changes. systemd creates the
// data directory and the socket's directory. An x509pop key, readable only by
// root, reaches the agent's user as a credential; a DevID's blobs are useless
// off the TPM, which the agent opens through the tss group, and tpm-udev
// gives /dev/tpmrm0 to that group.
// It also installs gcp-svid, for units fetching GCP credentials with their
// SVIDs, and jwt-svid, for containers reading their JWT-SVIDs from files.
func (a *Agent) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("spire.agent doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	system := bundle.Manager{Init: bundle.Systemd}

	b.User(bundle.User{Name: user, UID: a.UID, GID: a.UID, Home: data, Shell: "/usr/sbin/nologin"})

	release := a.Release
	b.File(bundle.File{Path: bin, Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Artifact: &release})

	b.Dir(bundle.Dir{Path: conf, Owner: modules.RootOwner, Mode: 0o755})
	switch {
	case a.X509Pop != nil && a.TPMDevID == nil:
		b.File(bundle.File{Path: conf + "/x509pop.pem", Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
			Parts: []bundle.Part{bundle.Text(a.X509Pop.Certificate)}})
		b.File(bundle.File{Path: conf + "/x509pop.key", Owner: modules.RootOwner, Mode: 0o600, Unit: unit,
			Parts: []bundle.Part{{Secret: &bundle.Secret{Ref: a.X509Pop.Key.Op}}, bundle.Text("\n")}})
	case a.TPMDevID != nil && a.X509Pop == nil:
		b.Package("tpm-udev")
		for _, f := range []struct {
			name string
			part bundle.Part
		}{
			{"devid.pem", bundle.Text(a.TPMDevID.Certificate)},
			{"devid.pub", bundle.Bytes(a.TPMDevID.Public)},
			{"devid.priv", bundle.Bytes(a.TPMDevID.Private)},
		} {
			b.File(bundle.File{Path: conf + "/" + f.name, Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
				Parts: []bundle.Part{f.part}})
		}
	default:
		return fmt.Errorf("spire.agent on %s needs one of x509pop and tpmDevID", h.Name)
	}

	for _, f := range []struct {
		path, tmpl string
		reloads    *bundle.Manager
	}{
		{conf + "/agent.conf", "agent.conf.tmpl", nil},
		{"/etc/systemd/system/" + unit, "spire-agent.service.tmpl", &system},
	} {
		file := bundle.File{Path: f.path, Owner: modules.RootOwner, Mode: 0o644, Unit: unit, Reloads: f.reloads}
		if err := b.Template(file, tmpl, f.tmpl, a); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})

	// For services authenticating to GCP with their SVIDs, such as offsite
	// backups, and containers reading their JWT-SVIDs from files.
	b.Package("jq")
	b.Dir(bundle.Dir{Path: "/usr/local/libexec/spire", Owner: modules.RootOwner, Mode: 0o755})
	args := map[string]string{"Bin": bin, "Socket": SocketDir + "/api.sock"}
	for _, f := range []struct{ path, tmpl string }{
		{GCPSVID, "gcp-svid.tmpl"},
		{JWTSVID, "jwt-svid.tmpl"},
	} {
		if err := b.Template(bundle.File{Path: f.path, Owner: modules.RootOwner, Mode: 0o755}, tmpl, f.tmpl, args); err != nil {
			return err
		}
	}
	return nil
}
