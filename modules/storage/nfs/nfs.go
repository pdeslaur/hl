// Package nfs mounts the lab's NAS shares a host's services use, as volumes
// or backup repositories, with systemd mount units: the host module the
// services ask for, never named in a spec.
package nfs

import (
	"embed"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// NFS mounts shares of an NFS server at boot. systemd creates missing mount
// points. A timer heals the shares every 2 minutes: it mounts any share left
// unmounted, as when the server was still booting, and remounts any whose
// handle went stale, as when the server recreated its export, then restarts
// the pods mounting it.
type NFS struct {
	Server  string           `json:"server"`
	Options string           `json:"options"`
	Mounts  map[string]Mount `json:"mounts"`
	// Tmpfs is a directory of a read-only root the mount points are under,
	// mounted as a tmpfs first so systemd can create them.
	Tmpfs string `json:"tmpfs,omitempty"`
}

// Mount is a share, by its mount point.
type Mount struct {
	Description string `json:"description"`
	Export      string `json:"export"`
	// Options replaces the module's Options when set.
	Options string `json:"options,omitempty"`
	// Pods are the services whose pods mount the share, restarted once it's
	// mounted again: their containers hold the old mount.
	Pods []string `json:"pods,omitempty"`
}

// Unit returns the name of the mount unit for a mount point without
// characters systemd escapes, as #NFS requires.
func Unit(where string) string {
	return strings.ReplaceAll(strings.TrimPrefix(where, "/"), "/", "-") + ".mount"
}

// Render adds a mount unit per share, in the order of mount points. A changed
// unit is started, never restarted: unmounting a share in use fails.
func (n *NFS) Render(_ modules.Host, b *modules.Builder) error {
	b.Package("nfs-common")
	system := bundle.Manager{Init: bundle.Systemd}
	if n.Tmpfs != "" {
		if err := n.renderTmpfs(b, system); err != nil {
			return err
		}
	}
	for _, where := range slices.Sorted(maps.Keys(n.Mounts)) {
		m := n.Mounts[where]
		unit := Unit(where)
		options := n.Options
		if m.Options != "" {
			options = m.Options
		}
		f := bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Unit: unit, Reloads: &system}
		if err := b.Template(f, tmpl, "mount.tmpl", map[string]string{
			"Description": m.Description,
			"What":        n.Server + ":" + m.Export,
			"Where":       where,
			"Options":     options,
		}); err != nil {
			return err
		}
		b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Start, Enable: true})
	}
	if len(n.Mounts) > 0 {
		return n.renderHeal(b, system)
	}
	return nil
}

// Heal mounts the shares it is given that aren't mounted, remounts those
// whose handles went stale, and restarts the pods mounting either.
const Heal = "/usr/local/libexec/nfs/nfs-heal"

// healUnit is the oneshot running Heal on every share, and its timer's name.
const healUnit = "nfs-heal"

const (
	// shareTimeout is more than Heal can spend on a share, its pods aside: 10
	// seconds each for stat and umount, then a restart of its mount unit. That
	// one unmounts, then mounts, and systemd waits up to 90 seconds, its
	// default, for each to finish, again after SIGTERM and again after SIGKILL.
	shareTimeout = 10 * time.Minute
	// podTimeout is how long Heal waits for a user manager to take a pod's
	// restart.
	podTimeout = 10 * time.Second
)

// healTimeout is how long a run of Heal may take: longer than one in which
// everything times out.
func (n *NFS) healTimeout() time.Duration {
	var timeout time.Duration
	for _, m := range n.Mounts {
		timeout += shareTimeout + time.Duration(len(m.Pods))*podTimeout
	}
	return timeout
}

// renderHeal adds Heal and a timer running it on every share every 2
// minutes. A changed oneshot is only reloaded: the timer runs it.
func (n *NFS) renderHeal(b *modules.Builder, system bundle.Manager) error {
	b.Dir(bundle.Dir{Path: path.Dir(Heal), Owner: modules.RootOwner, Mode: 0o755})
	if err := b.Template(bundle.File{Path: Heal, Owner: modules.RootOwner, Mode: 0o755}, tmpl, "nfs-heal.tmpl", nil); err != nil {
		return err
	}
	// Each share's mount point, then the services whose pods mount it.
	var args, units []string
	for _, where := range slices.Sorted(maps.Keys(n.Mounts)) {
		arg := where
		if pods := n.Mounts[where].Pods; len(pods) > 0 {
			arg += "=" + strings.Join(pods, ",")
		}
		args = append(args, arg)
		units = append(units, Unit(where))
	}
	data := map[string]any{"Script": Heal, "Args": args, "Units": units, "Timeout": int64(n.healTimeout() / time.Second)}
	for _, f := range []bundle.File{
		{Path: "/etc/systemd/system/" + healUnit + ".service"},
		{Path: "/etc/systemd/system/" + healUnit + ".timer", Unit: healUnit + ".timer"},
	} {
		f.Owner, f.Mode, f.Reloads = modules.RootOwner, 0o644, &system
		if err := b.Template(f, tmpl, path.Base(f.Path)+".tmpl", data); err != nil {
			return err
		}
	}
	b.Unit(bundle.Unit{Manager: system, Name: healUnit + ".timer", OnChange: bundle.Start, Enable: true})
	return nil
}

// renderTmpfs adds the tmpfs mount every share's mount point is under.
func (n *NFS) renderTmpfs(b *modules.Builder, system bundle.Manager) error {
	for where := range n.Mounts {
		if !strings.HasPrefix(where, n.Tmpfs+"/") {
			return fmt.Errorf("%s isn't under the tmpfs %s", where, n.Tmpfs)
		}
	}
	unit := Unit(n.Tmpfs)
	f := bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Unit: unit, Reloads: &system}
	if err := b.Template(f, tmpl, "tmpfs.tmpl", map[string]string{"Where": n.Tmpfs}); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Start, Enable: true})
	return nil
}
