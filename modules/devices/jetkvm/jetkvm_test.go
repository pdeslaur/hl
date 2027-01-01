package jetkvm

import (
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// TestNeedsInitD refuses a systemd host, which isn't a JetKVM.
func TestNeedsInitD(t *testing.T) {
	host := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd}}
	for _, tt := range []struct {
		name   string
		module interface {
			Render(modules.Host, *modules.Builder) error
		}
		want string
	}{
		{"tls", &TLS{Hook: "/etc/lego/hook"}, "devices.jetkvm.tls doesn't support pi01's init, systemd"},
		{"blockHTTP", &BlockHTTP{InitScript: "S15block-http"}, "devices.jetkvm.blockHTTP doesn't support pi01's init, systemd"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.module.Render(host, modules.NewBuilder(&bundle.Bundle{}, tt.name, map[string]string{}))
			if err == nil || err.Error() != tt.want {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
