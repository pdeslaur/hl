package hlet

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agentbin"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

const (
	// Snapshot is where hl-snapshot.service writes the host's snapshot, which
	// hlet reads.
	Snapshot = "/run/hlet/snapshot.json"
	// Bin is the hlet binary hl installs, from its own build.
	Bin = "/usr/local/bin/hlet"
	// SELinuxModule labels the agent's directory on a host enforcing SELinux,
	// where systemd refuses to execute what's under /var/lib, var_lib_t, and
	// lets the system bus use the snapshot's pipes to reach user managers;
	// semodule names the module after the file.
	SELinuxModule = "/usr/local/share/hlet/hl-agent.cil"

	user = "hlet"
	unit = "hlet.service"
	// restart is the timer's oneshot, restarting hlet with a fresh SVID.
	restart = "hlet-restart"
	// svidDir holds the SVID hlet's unit fetches, its RuntimeDirectory.
	svidDir = "/run/hlet-svid"
	// samplesDir holds the samples hlet keeps across its restarts, but not
	// reboots: its other RuntimeDirectory.
	samplesDir = "/run/hlet-samples"
)

// Host is hlet's end on a host with services, which each service's hlet asks
// for: hlet itself, serving the dashboard as the hlet system user, and
// hl-snapshot.service, writing the snapshot hlet serves from a timer every
// minute.
type Host struct {
	// Dashboard is the SPIFFE ID of the dashboard, the only client hlet
	// serves.
	Dashboard string `json:"dashboard"`
	Port      int    `json:"port"`
	// UID is hlet's user and group's.
	UID int `json:"uid"`
	// Admins is whose requests to act on services hlet accepts; nil to refuse
	// them all.
	Admins *Admins `json:"admins,omitempty"`
}

// Admins are the users with every one of Claims, whom Issuer signs in to the
// dashboard, its client ClientID.
type Admins struct {
	Issuer   string            `json:"issuer"`
	ClientID string            `json:"clientID"`
	Claims   map[string]string `json:"claims"`
}

// env returns the lines of hlet's unit setting what it checks tokens against.
func (a *Admins) env() ([]string, error) {
	if a == nil {
		return nil, nil
	}
	claims, err := json.Marshal(a.Claims)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, e := range []string{"HLET_ISSUER=" + a.Issuer, "HLET_CLIENT_ID=" + a.ClientID, "HLET_ADMIN_CLAIMS=" + string(claims)} {
		// systemd expands specifiers, such as %h.
		lines = append(lines, "Environment="+strings.ReplaceAll(pod.QuoteEnv(e), "%", "%%"))
	}
	return lines, nil
}

// Render adds the hlet user and its binary; hlet.service, fetching its SVID
// before each start and restarted by a timer every 12 hours, well within
// the SVID's lifetime; and hl-snapshot.service, running the agent through
// the link hl keeps to it into /run/hlet, which the hlet group reads, and
// its timer, which starts it a minute after boot, or at once on a host
// already up, then a minute after each run. It installs polkit, which decides
// what hlet may start (HLet.Extend). On a host enforcing SELinux, the
// agent's directory is labeled for systemd to run it.
func (h *Host) Render(host modules.Host, b *modules.Builder) error {
	if host.Platform.Init != bundle.Systemd {
		return fmt.Errorf("hlet doesn't support %s's init, %s", host.Name, host.Platform.Init)
	}
	if h.Dashboard == "" {
		return fmt.Errorf("hlet needs the lab's identity, which names the dashboard")
	}
	if host.Platform.LSM == bundle.SELinux {
		if err := selinux(host.Platform, b); err != nil {
			return err
		}
	}
	bin, err := agentbin.Hlet(host.Platform.Arch)
	if err != nil {
		return err
	}
	agent, err := workloadidentity.Host()
	if err != nil {
		return err
	}
	adminEnv, err := h.Admins.env()
	if err != nil {
		return err
	}

	b.Package("polkitd")
	system := bundle.Manager{Init: bundle.Systemd}
	b.User(bundle.User{Name: user, UID: h.UID, GID: h.UID, Home: "/var/lib/hlet", Shell: "/usr/sbin/nologin"})
	b.File(bundle.File{Path: Bin, Owner: modules.RootOwner, Mode: 0o755, Unit: unit, Parts: []bundle.Part{bundle.Bytes(bin)}})

	data := map[string]any{
		"Agent":        host.Platform.AgentLink(),
		"State":        host.Platform.StateDir,
		"Snapshot":     Snapshot,
		"SnapshotBase": path.Base(path.Dir(Snapshot)),
		"Bin":          Bin,
		"User":         user,
		"Unit":         unit,
		"AgentUnit":    agent.Unit(),
		"FetchX509":    agent.FetchX509(svidDir),
		"SVIDDir":      svidDir,
		"SVIDBase":     path.Base(svidDir),
		"Samples":      samplesDir + "/samples.json",
		"SamplesBase":  path.Base(samplesDir),
		"Port":         strconv.Itoa(h.Port),
		"Dashboard":    h.Dashboard,
		"Link":         host.Link,
		"AdminEnv":     adminEnv,
	}
	for _, f := range []bundle.File{
		{Path: "/etc/systemd/system/" + unit, Unit: unit},
		{Path: "/etc/systemd/system/hl-snapshot.service"},
		{Path: "/etc/systemd/system/hl-snapshot.timer", Unit: "hl-snapshot.timer"},
		// A changed oneshot is only reloaded: running it would restart hlet.
		{Path: "/etc/systemd/system/" + restart + ".service"},
		{Path: "/etc/systemd/system/" + restart + ".timer", Unit: restart + ".timer"},
	} {
		f.Owner, f.Mode, f.Reloads = modules.RootOwner, 0o644, &system
		if err := b.Template(f, tmpl, path.Base(f.Path)+".tmpl", data); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: "hl-snapshot.timer", OnChange: bundle.Restart, Enable: true})
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})
	b.Unit(bundle.Unit{Manager: system, Name: restart + ".timer", OnChange: bundle.Start, Enable: true})
	return nil
}

// selinux installs the module labeling the agent's directory bin_t, and
// relabels what it already holds.
func selinux(p bundle.Platform, b *modules.Builder) error {
	dir := path.Dir(p.AgentLink())
	b.Dir(bundle.Dir{Path: path.Dir(SELinuxModule), Owner: modules.RootOwner, Mode: 0o755})
	return b.Template(bundle.File{Path: SELinuxModule, Owner: modules.RootOwner, Mode: 0o644,
		Trigger: []string{"sh", "-c", fmt.Sprintf("semodule -i %s && restorecon -R %s", SELinuxModule, dir)}},
		tmpl, "hl-agent.cil.tmpl", map[string]string{"Dir": regexp.QuoteMeta(dir)})
}
