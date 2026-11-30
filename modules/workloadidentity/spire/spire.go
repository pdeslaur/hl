// Package spire gives workloads their SPIFFE IDs with SPIRE: an
// implementation of the workloadidentity concept, workloadidentity.spire,
// and the SPIRE agent, which hl adds to hosts whose services or host modules
// use a SPIFFE ID, from the lab's identity (schema.#SPIRE).
package spire

import (
	"embed"
	"fmt"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

const (
	unit = "spire-agent.service"
	user = "spire-agent"
	data = "/var/lib/spire-agent"
	conf = "/etc/spire-agent"
	// Bin is the agent's binary, also its CLI for fetching SVIDs.
	Bin = "/usr/local/bin/spire-agent"
	// SocketDir holds the Workload API socket; sidecars mount it.
	SocketDir = "/run/spire/agent/public"
	// Socket is the Workload API socket.
	Socket = SocketDir + "/api.sock"
	// GCPSVID prints a JWT-SVID for the audience it is given, as Google's
	// executable-sourced credentials expect.
	GCPSVID = "/usr/local/libexec/spire/gcp-svid"
	// JWTSVID writes a JWT-SVID for the audience it is given to a file.
	JWTSVID = "/usr/local/libexec/spire/jwt-svid"
)

// Agent runs the SPIRE agent of a host, from the lab's identity. It attests
// the host with the DevID `hl host devid` made in its TPM, and serves the
// Workload API to every service at Socket, attesting workloads by their
// systemd unit and unix user.
type Agent struct {
	Lab   Lab
	DevID *DevID
}

// DevID mirrors schema.#HostIdentity.devid: a DevID certificate and the
// blobs of its key, which only the host's TPM can load.
type DevID struct {
	Certificate string `json:"certificate"`
	Public      []byte `json:"public"`
	Private     []byte `json:"private"`
}

// agentConf is what agent.conf reads.
type agentConf struct {
	TrustDomain, ServerAddress, TrustBundleURL, AvailabilityTarget string
	ServerPort                                                     int
}

// Render adds the agent's user, binary, config, the host's DevID and its
// systemd service, restarted when any of them changes. systemd creates the
// data directory and the socket's directory. The DevID's blobs are useless
// off the TPM, which the agent opens through the tss group; tpm-udev gives
// /dev/tpmrm0 to that group.
// It also installs gcp-svid, for units fetching GCP credentials with their
// SVIDs, and jwt-svid, for containers reading their JWT-SVIDs from files.
func (a *Agent) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("the SPIRE agent doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	if a.DevID == nil {
		return fmt.Errorf("%s sets no identity.devid for its SPIRE agent to attest with", h.Name)
	}
	sha, ok := a.Lab.Agent.SHA256[h.Platform.Arch]
	if !ok {
		return fmt.Errorf("identity.agent.sha256 has no %s release, %s's arch", h.Platform.Arch, h.Name)
	}
	v := a.Lab.Version
	release := bundle.Artifact{
		URL:     fmt.Sprintf("https://github.com/spiffe/spire/releases/download/v%s/spire-%s-linux-%s-musl.tar.gz", v, v, h.Platform.Arch),
		SHA256:  sha,
		Extract: "spire-" + v + "/bin/spire-agent",
	}
	system := bundle.Manager{Init: bundle.Systemd}

	b.User(bundle.User{Name: user, UID: a.Lab.Agent.UID, GID: a.Lab.Agent.UID, Home: data, Shell: "/usr/sbin/nologin"})

	b.File(bundle.File{Path: Bin, Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Artifact: &release})

	b.Dir(bundle.Dir{Path: conf, Owner: modules.RootOwner, Mode: 0o755})
	b.Package("tpm-udev")
	for _, f := range []struct {
		name string
		part bundle.Part
	}{
		{"devid.pem", bundle.Text(a.DevID.Certificate)},
		{"devid.pub", bundle.Bytes(a.DevID.Public)},
		{"devid.priv", bundle.Bytes(a.DevID.Private)},
	} {
		b.File(bundle.File{Path: conf + "/" + f.name, Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
			Parts: []bundle.Part{f.part}})
	}

	c := agentConf{
		TrustDomain:        a.Lab.TrustDomain,
		ServerAddress:      a.Lab.Address(a.Lab.Server.Service),
		ServerPort:         a.Lab.Server.Port,
		TrustBundleURL:     a.Lab.Agent.TrustBundleURL,
		AvailabilityTarget: a.Lab.Agent.AvailabilityTarget,
	}
	for _, f := range []struct {
		path, tmpl string
		reloads    *bundle.Manager
	}{
		{conf + "/agent.conf", "agent.conf.tmpl", nil},
		{"/etc/systemd/system/" + unit, "spire-agent.service.tmpl", &system},
	} {
		file := bundle.File{Path: f.path, Owner: modules.RootOwner, Mode: 0o644, Unit: unit, Reloads: f.reloads}
		if err := b.Template(file, tmpl, f.tmpl, c); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})

	// For services authenticating to GCP with their SVIDs, such as offsite
	// backups, and containers reading their JWT-SVIDs from files.
	b.Package("jq")
	b.Dir(bundle.Dir{Path: "/usr/local/libexec/spire", Owner: modules.RootOwner, Mode: 0o755})
	args := map[string]string{"Bin": Bin, "Socket": Socket}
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
