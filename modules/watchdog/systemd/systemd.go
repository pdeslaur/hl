// Package systemd resets a hung host with its hardware watchdog, which
// systemd keeps from expiring. Its options are #Watchdog in systemd.cue.
package systemd

import (
	"fmt"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("watchdog.systemd", func() any { return new(Watchdog) })
}

// Conf is the path of the drop-in to systemd's own configuration.
const Conf = "/etc/systemd/system.conf.d/watchdog.conf"

// apply has systemd read the setting, which a daemon-reload may not. systemd
// only logs a missing device, so it is checked first.
const apply = `test -c /dev/watchdog0 || { echo "no hardware watchdog: /dev/watchdog0 is missing" >&2; exit 1; }; systemctl daemon-reexec`

// Watchdog mirrors #Watchdog.
type Watchdog struct {
	Timeout string `json:"timeout"`
}

// Render writes the drop-in and has systemd apply it.
func (w *Watchdog) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("watchdog.systemd needs systemd, which %s's platform doesn't have", h.Name)
	}
	b.File(bundle.File{
		Path: Conf, Owner: modules.RootOwner, Mode: 0o644,
		Parts:   []bundle.Part{bundle.Text(fmt.Sprintf("[Manager]\nRuntimeWatchdogSec=%s\n", w.Timeout))},
		Trigger: []string{"sh", "-c", apply},
	})
	return nil
}
