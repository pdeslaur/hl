// Package nfs mounts NFS shares with systemd mount units. Its options are
// #NFS in nfs.cue.
package nfs

import (
	"embed"
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

// NFS mirrors #NFS.
type NFS struct {
	Server  string           `json:"server"`
	Options string           `json:"options"`
	Mounts  map[string]Mount `json:"mounts"`
}

// Mount is a share, by its mount point.
type Mount struct {
	Description string `json:"description"`
	Export      string `json:"export"`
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
	for _, where := range slices.Sorted(maps.Keys(n.Mounts)) {
		m := n.Mounts[where]
		text, err := modules.Render(tmpl, "mount.tmpl", map[string]string{
			"Description": m.Description,
			"What":        n.Server + ":" + m.Export,
			"Where":       where,
			"Options":     n.Options,
		})
		if err != nil {
			return err
		}
		unit := Unit(where)
		b.File(bundle.File{Path: "/etc/systemd/system/" + unit, Owner: "root:root", Mode: 0o644, Unit: unit,
			Reloads: &system, Parts: []bundle.Part{bundle.Text(text)}})
		b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Start, Enable: true})
	}
	return nil
}
