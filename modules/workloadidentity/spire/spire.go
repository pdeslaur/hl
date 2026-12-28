// Package spire gives workloads their SPIFFE IDs with SPIRE: an
// implementation of the workloadidentity concept, workloadidentity.spire,
// and the SPIRE agent, which hl adds to hosts whose services or host modules
// use a SPIFFE ID, from the lab's identity (schema.#SPIRE).
package spire

import (
	"crypto/sha1"
	"embed"
	"encoding/pem"
	"fmt"

	"github.com/spiffe/go-spiffe/v2/spiffeid"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/version"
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
		if r.Needs.SPIFFE || len(r.Needs.SPIFFEDelegates) > 0 {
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
	delegate, err := delegateOf(reqs, lab.Version)
	if err != nil {
		return nil, err
	}
	var hi hostIdentity
	if rawHost := h.HostConfig["identity"]; len(rawHost) > 0 && string(rawHost) != "null" {
		if err := modules.Strict(rawHost, &hi); err != nil {
			return nil, fmt.Errorf("host identity: %w", err)
		}
	}
	agent := &Agent{Lab: lab, DevID: hi.DevID, Delegate: delegate}
	if hi.X509Pop != nil {
		agent.X509Pop = hi.X509Pop.Certificate
	}
	return []modules.HostModule{{Name: "spire", Module: agent}}, nil
}

// minDelegateVersion is the oldest SPIRE hl opens the DelegatedIdentity API
// of: older ones also give a delegate the JWT-SVIDs of admin and downstream
// entries.
const minDelegateVersion = "1.15.2"

// delegateOf returns the one delegate reqs ask for, nil without one, for a
// lab running SPIRE v.
func delegateOf(reqs []modules.CapabilityRequest, v string) (*modules.SPIFFEDelegate, error) {
	var delegate *modules.SPIFFEDelegate
	var from string
	for _, r := range reqs {
		for _, d := range r.Needs.SPIFFEDelegates {
			// The agent wouldn't start with an invalid ID.
			if err := spiffeid.ValidatePathSegment(d.Workload); err != nil {
				return nil, fmt.Errorf("%s asks for a SPIRE delegate with an invalid workload, %q: %w", r.From, d.Workload, err)
			}
			switch {
			case d.GID <= 0:
				return nil, fmt.Errorf("%s asks for a SPIRE delegate with group %d, not its user's own", r.From, d.GID)
			case delegate == nil:
				delegate, from = &d, r.From
			case *delegate != d:
				return nil, fmt.Errorf("%s and %s ask for different SPIRE delegates, but a host has one: %s with group %d and %s with group %d",
					from, r.From, delegate.Workload, delegate.GID, d.Workload, d.GID)
			}
		}
	}
	if delegate != nil && version.Older(v, minDelegateVersion) {
		return nil, fmt.Errorf("%s asks for a SPIRE delegate, which needs SPIRE %s or later: identity.version is %s", from, minDelegateVersion, v)
	}
	return delegate, nil
}

//go:embed templates/*.tmpl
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
	// AdminDir holds the DelegatedIdentity API's socket, on a host with a
	// delegate. SPIRE refuses one in or below SocketDir. No container may
	// mount it.
	AdminDir = "/run/spire/admin"
	// AdminSocket is the DelegatedIdentity API's socket.
	AdminSocket = AdminDir + "/api.sock"
	// adminTmpfiles has systemd-tmpfiles create AdminDir at each boot.
	adminTmpfiles = "/etc/tmpfiles.d/spire-admin.conf"
	// GCPSVID prints a JWT-SVID for the audience it is given, as Google's
	// executable-sourced credentials expect.
	GCPSVID = "/usr/local/libexec/spire/gcp-svid"
	// JWTSVID writes a JWT-SVID for the audience it is given to a file.
	JWTSVID = "/usr/local/libexec/spire/jwt-svid"
)

// Agent runs the SPIRE agent of a host, from the lab's identity. It attests
// the host with the DevID `hl host devid` made in its TPM, or, on a host
// without one, with x509pop: a key `hl host devid` made on its disk and a
// certificate it signed for itself. It serves the Workload API to every
// service at Socket, attesting workloads by their systemd unit and unix
// user.
type Agent struct {
	Lab   Lab
	DevID *DevID
	// X509Pop is the certificate of a host attesting with x509pop.
	X509Pop string
	// Delegate is the host's workload using the DelegatedIdentity API; nil
	// leaves the API off.
	Delegate *modules.SPIFFEDelegate
}

// DevID mirrors schema.#HostIdentity.devid: a DevID certificate and the
// blobs of its key, which only the host's TPM can load.
type DevID struct {
	Certificate string `json:"certificate"`
	Public      []byte `json:"public"`
	Private     []byte `json:"private"`
}

// x509popDir holds the keys of a host's x509pop certificates, named by their
// SHA-1 fingerprints, matching internal/devid.X509PopDir.
const x509popDir = "/etc/spire-agent/x509pop"

// x509popKey returns the path of the key of the PEM-encoded x509pop
// certificate.
func x509popKey(certPEM []byte) (string, error) {
	b, _ := pem.Decode(certPEM)
	if b == nil || b.Type != "CERTIFICATE" {
		return "", fmt.Errorf("not a PEM certificate")
	}
	return fmt.Sprintf("%s/%x.key", x509popDir, sha1.Sum(b.Bytes)), nil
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
	// DelegateID is the SPIFFE ID of the host's delegate; empty without one.
	DelegateID string
	// AdminDir and AdminSocket are the constants, for a delegate.
	AdminDir, AdminSocket string
}

// Render adds the agent's user, binary, config, the host's DevID or x509pop
// certificate and its systemd service, restarted when any of them changes.
// systemd creates the data directory and the socket's directory. The
// DevID's blobs are useless off the TPM, which the agent opens through the
// tss group; tpm-udev gives /dev/tpmrm0 to that group. An x509pop key stays
// in X509PopDir, readable by root alone: the unit passes it to the agent as
// a credential.
// With a delegate, it also turns on the DelegatedIdentity API, its socket in
// a directory only the delegate's group may enter.
// It also installs gcp-svid, for units fetching GCP credentials with their
// SVIDs, and jwt-svid, for containers reading their JWT-SVIDs from files.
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

	b.User(bundle.User{Name: user, UID: a.Lab.Agent.UID, GID: a.Lab.Agent.UID, Home: data, Shell: "/usr/sbin/nologin"})

	b.File(bundle.File{Path: Bin, Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Artifact: &release})

	b.Dir(bundle.Dir{Path: conf, Owner: modules.RootOwner, Mode: 0o755})
	c := agentConf{
		TrustDomain:        a.Lab.TrustDomain,
		ServerAddress:      a.Lab.Address(a.Lab.Server.Service),
		ServerPort:         a.Lab.Server.Port,
		TrustBundleURL:     a.Lab.Agent.TrustBundleURL,
		AvailabilityTarget: a.Lab.Agent.AvailabilityTarget,
	}
	if d := a.Delegate; d != nil {
		c.DelegateID = a.Lab.HostID(h.Name, d.Workload)
		c.AdminDir, c.AdminSocket = AdminDir, AdminSocket
		// Not a bundle.Dir, whose mode drops the setgid bit, which gives the
		// socket the delegate's group, and which a reboot would lose. The
		// agent restarts with a change, for a socket of the new group.
		if err := b.Template(bundle.File{Path: adminTmpfiles, Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
			Trigger: []string{"systemd-tmpfiles", "--create", adminTmpfiles}},
			tmpl, "spire-admin.conf.tmpl", map[string]any{"Dir": AdminDir, "User": user, "GID": d.GID}); err != nil {
			return err
		}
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
		keyPath, err := x509popKey([]byte(a.X509Pop))
		if err != nil {
			return fmt.Errorf("%s's x509pop certificate: %w", h.Name, err)
		}
		c.X509PopKey = keyPath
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
