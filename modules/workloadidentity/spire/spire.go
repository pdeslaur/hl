// Package spire gives workloads their SPIFFE IDs with SPIRE: an
// implementation of the workloadidentity concept, workloadidentity.spire,
// and the SPIRE agent, which hl adds to hosts whose services or host modules
// use a SPIFFE ID, from the lab's identity (schema.#SPIRE).
package spire

import (
	"embed"
	"fmt"
	"path"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.RegisterProvider("spire", 0, modules.ProviderFunc(provide))
}

type hostIdentity struct {
	Attest  string `json:"attest"`
	DevID   *DevID `json:"devid,omitempty"`
	X509Pop *struct {
		Certificate string `json:"certificate"`
	} `json:"x509pop,omitempty"`
	Next *struct {
		Certificate string `json:"certificate"`
	} `json:"next,omitempty"`
}

func provide(h modules.HostSpec, reqs []modules.CapabilityRequest) ([]modules.HostModule, error) {
	var requester string
	for _, r := range reqs {
		if r.Needs.SPIFFE {
			requester = r.From
			break
		}
	}
	if requester == "" {
		return nil, nil
	}
	rawLab := h.Lab["identity"]
	if len(rawLab) == 0 || string(rawLab) == "null" {
		return nil, fmt.Errorf("%s uses a SPIFFE ID, but the lab sets no identity", requester)
	}
	var lab Lab
	if err := modules.Strict(rawLab, &lab); err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	var hi hostIdentity
	if rawHost := h.HostConfig["identity"]; len(rawHost) > 0 && string(rawHost) != "null" {
		if err := modules.Strict(rawHost, &hi); err != nil {
			return nil, fmt.Errorf("host identity: %w", err)
		}
	}
	agent := &Agent{Lab: lab, DevID: hi.DevID}
	if hi.X509Pop != nil {
		agent.X509Pop = hi.X509Pop.Certificate
	}
	return []modules.HostModule{{Name: "spire", Module: agent}}, nil
}

var (
	//go:embed hl-spire.cil
	selinuxPolicy string
	//go:embed templates/*.tmpl
	files embed.FS
)

var tmpl = modules.Templates(files)

const (
	unit = "spire-agent.service"
	user = "spire-agent"
	data = "/var/lib/spire-agent"
	conf = "/etc/spire-agent"
	// bin is the agent's binary, also its CLI for fetching SVIDs.
	bin = "/usr/local/bin/spire-agent"
	// socketDir holds the Workload API socket; sidecars mount it.
	socketDir = "/run/spire/agent/public"
	// socket is the Workload API socket.
	socket = socketDir + "/api.sock"
	// gcpSVID prints a JWT-SVID for the audience it is given, as Google's
	// executable-sourced credentials expect.
	gcpSVID = "/usr/local/libexec/spire/gcp-svid"
	// jwtSVID writes a JWT-SVID for the audience it is given to a file.
	jwtSVID = "/usr/local/libexec/spire/jwt-svid"
	// selinuxModule lets containers reach socket on a host enforcing SELinux;
	// semodule names the module after the file.
	selinuxModule = "/usr/local/share/spire/hl-spire.cil"
)

// Agent runs the SPIRE agent of a host, from the lab's identity. It attests
// the host with the DevID `hl host devid` made in its TPM, or, on a host
// without one, with x509pop: a key `hl host devid` made on its disk and a
// certificate it signed for itself. It serves the Workload API to every
// service at socket, attesting workloads by their systemd unit and unix
// user.
type Agent struct {
	Lab   Lab
	DevID *DevID
	// X509Pop is the certificate of a host attesting with x509pop.
	X509Pop string
}

// DevID mirrors schema.#HostIdentity.devid: a DevID certificate and the
// blobs of its key, which only the host's TPM can load.
type DevID struct {
	Certificate string `json:"certificate"`
	Public      []byte `json:"public"`
	Private     []byte `json:"private"`
}

// x509popCredential is the name the agent's unit passes the x509pop key
// to the agent under.
const x509popCredential = "x509pop.key"

// agentConf is what agent.conf and the unit read.
type agentConf struct {
	TrustDomain, ServerAddress, TrustBundleURL, AvailabilityTarget string
	ServerPort                                                     int
	// X509PopKey is the key of the host's x509pop certificate, which the
	// unit loads as a credential; empty for a DevID.
	X509PopKey string
	// X509PopCredential is where the agent reads it.
	X509PopCredential string
}

// Render adds the agent's user, binary, config, the host's DevID or x509pop
// certificate and its systemd service, restarted when any of them changes.
// systemd creates the data directory and the socket's directory. The
// DevID's blobs are useless off the TPM, which the agent opens through the
// tss group; tpm-udev gives /dev/tpmrm0 to that group. An x509pop key stays
// in devid.X509PopDir, readable by root alone: the unit passes it to the
// agent as a credential.
// It also installs gcp-svid, for units fetching GCP credentials with their
// SVIDs, and jwt-svid, for containers reading their JWT-SVIDs from files.
// On a host enforcing SELinux, it also installs a policy module letting
// containers reach the socket.
func (a *Agent) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("the SPIRE agent doesn't support %s's init, %s", h.Name, h.Platform.Init)
	}
	if a.DevID == nil && a.X509Pop == "" {
		return fmt.Errorf("%s has no DevID or x509pop certificate for its SPIRE agent to attest with: run hl host devid %s", h.Name, h.Name)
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

	if h.Platform.LSM == bundle.SELinux {
		b.Dir(bundle.Dir{Path: path.Dir(selinuxModule), Owner: modules.RootOwner, Mode: 0o755})
		b.File(bundle.File{Path: selinuxModule, Owner: modules.RootOwner, Mode: 0o644,
			Trigger: []string{"semodule", "-i", selinuxModule},
			Parts:   []bundle.Part{bundle.Text(selinuxPolicy)}})
	}

	b.User(bundle.User{Name: user, UID: a.Lab.Agent.UID, GID: a.Lab.Agent.UID, Home: data, Shell: "/usr/sbin/nologin"})

	b.File(bundle.File{Path: bin, Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Artifact: &release})

	b.Dir(bundle.Dir{Path: conf, Owner: modules.RootOwner, Mode: 0o755})
	c := agentConf{
		TrustDomain:        a.Lab.TrustDomain,
		ServerAddress:      a.Lab.address(a.Lab.Server.Service),
		ServerPort:         a.Lab.Server.Port,
		TrustBundleURL:     a.Lab.Agent.TrustBundleURL,
		AvailabilityTarget: a.Lab.Agent.AvailabilityTarget,
	}
	// The files the agent attests with, in conf.
	type file struct {
		name string
		part bundle.Part
	}
	var files []file
	if a.DevID != nil {
		b.Package("tpm-udev")
		files = append(files,
			file{"devid.pem", bundle.Text(a.DevID.Certificate)},
			file{"devid.pub", bundle.Bytes(a.DevID.Public)},
			file{"devid.priv", bundle.Bytes(a.DevID.Private)},
		)
	} else {
		fp, err := devid.Fingerprint([]byte(a.X509Pop))
		if err != nil {
			return fmt.Errorf("%s's x509pop certificate: %w", h.Name, err)
		}
		c.X509PopKey = devid.X509PopKey(fp)
		c.X509PopCredential = "/run/credentials/" + unit + "/" + x509popCredential
		files = append(files, file{"x509pop.pem", bundle.Text(a.X509Pop)})
	}
	for _, f := range files {
		b.File(bundle.File{Path: conf + "/" + f.name, Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
			Parts: []bundle.Part{f.part}})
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
	args := map[string]string{"Bin": bin, "Socket": socket}
	for _, f := range []struct{ path, tmpl string }{
		{gcpSVID, "gcp-svid.tmpl"},
		{jwtSVID, "jwt-svid.tmpl"},
	} {
		if err := b.Template(bundle.File{Path: f.path, Owner: modules.RootOwner, Mode: 0o755}, tmpl, f.tmpl, args); err != nil {
			return err
		}
	}
	return nil
}
