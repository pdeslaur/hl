// Package nfs mounts NFS shares with systemd mount units. Its options are
// #NFS in nfs.cue.
package nfs

import (
	"embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("storage.nfs", func() any { return new(NFS) })
}

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// NFS mirrors #NFS.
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
