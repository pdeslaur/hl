// Package udev opens a host's GPU render nodes to its services' containers
// with a udev rule. Its options are #Udev in udev.cue.
package udev

import (
	"fmt"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("gpu.udev", func() any { return new(Udev) })
}

// Rule is the udev rule's path.
const Rule = "/etc/udev/rules.d/70-hl-render.rules"

// rule makes render nodes 0666, as systemd's group-render-mode does by
// default, where a distribution builds it 0660.
const rule = `SUBSYSTEM=="drm", KERNEL=="renderD*", MODE="0666"` + "\n"

// Udev mirrors #Udev.
type Udev struct{}

// Render writes the rule and applies it to the render nodes present.
func (u *Udev) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("gpu.udev needs systemd's udev, which %s's platform doesn't have", h.Name)
	}
	b.File(bundle.File{
		Path: Rule, Owner: modules.RootOwner, Mode: 0o644, Parts: []bundle.Part{bundle.Text(rule)},
		Trigger: []string{"sh", "-c", "udevadm control --reload && udevadm trigger --subsystem-match=drm --action=change"},
	})
	return nil
}
