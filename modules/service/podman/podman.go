// Package podman installs what every service's rootless podman shares on a
// host: the podman capability (modules.Needs), which every service asks for.
package podman

import (
	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.RegisterProvider("podman", -30, modules.ProviderFunc(provide))
}

func provide(_ modules.HostSpec, reqs []modules.CapabilityRequest) ([]modules.HostModule, error) {
	for _, r := range reqs {
		if r.Needs.Podman {
			return []modules.HostModule{{Name: "podman", Module: &Podman{}}}, nil
		}
	}
	return nil, nil
}

// MinVersion is the oldest podman hl renders quadlets for: what the hosts'
// distributions ship, raised deliberately when they ship newer.
const MinVersion = "5.7.0"

// Requirement is podman at MinVersion, which every bundle installing or
// running podman requires.
var Requirement = bundle.Requirement{Program: "podman", MinVersion: MinVersion}

// Podman installs podman, so a host has it before its first service
// arrives, and masks podman's API in every user's systemd manager.
type Podman struct{}

// Render installs podman and masks its API: nothing uses it, and Debian
// starts it whenever a user's manager starts, both directly and through its
// socket, which sometimes fails. Masked in /etc/systemd/user rather than in
// each service user's own units, which can't exist before lingering starts
// that user's manager. An empty unit file is masked.
func (*Podman) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("podman")
	b.Require(Requirement)
	for _, u := range []string{"podman.socket", "podman.service"} {
		b.File(bundle.File{Path: "/etc/systemd/user/" + u, Owner: modules.RootOwner, Mode: 0o644})
	}
	return nil
}
