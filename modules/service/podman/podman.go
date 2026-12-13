// Package podman installs what every service's rootless podman shares on a
// host: the podman capability (modules.Needs), which every service asks for.
package podman

import (
	"path"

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

// DelegateDropIn is the systemd drop-in delegating cgroup controllers to user
// managers. openSUSE MicroOS ships 20-defaults-SUSE.conf which clears
// user@.service's Delegate= and sets DefaultMemoryAccounting=no in system.conf,
// leaving service and container cgroups without memory accounting; 80- sorts
// after SUSE's defaults (which recommend >70).
const DelegateDropIn = "/etc/systemd/system/user@.service.d/80-hl-delegate.conf"

const delegateConf = `[Service]
Delegate=pids memory cpu
MemoryAccounting=yes
`

// Podman installs podman, so a host has it before its first service
// arrives, masks podman's API in every user's systemd manager, and delegates
// cgroup controllers to user@.service for rootless container accounting.
type Podman struct{}

// Render installs podman, masks its API, and adds the user@.service drop-in:
// nothing uses the API, and Debian starts it whenever a user's manager starts,
// both directly and through its socket, which sometimes fails. Masked in
// /etc/systemd/user rather than in each service user's own units, which can't
// exist before lingering starts that user's manager. An empty unit file is
// masked.
func (*Podman) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("podman")
	b.Require(Requirement)
	for _, u := range []string{"podman.socket", "podman.service"} {
		b.File(bundle.File{Path: "/etc/systemd/user/" + u, Owner: modules.RootOwner, Mode: 0o644})
	}
	system := bundle.Manager{Init: bundle.Systemd}
	b.Dir(bundle.Dir{Path: path.Dir(DelegateDropIn), Owner: modules.RootOwner, Mode: 0o755})
	b.File(bundle.File{
		Path:    DelegateDropIn,
		Owner:   modules.RootOwner,
		Mode:    0o644,
		Reloads: &system,
		Parts:   []bundle.Part{bundle.Text(delegateConf)},
	})
	return nil
}
