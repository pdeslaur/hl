// Package apparmor extends a service with an apparmor field: rules it adds
// to one of its host's AppArmor profiles.
package apparmor

import (
	"fmt"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.apparmor", func() any { return new(AppArmor) })
}

// AppArmor mirrors a service's apparmor field.
type AppArmor struct {
	Profile string `json:"profile"`
	Local   string `json:"local"`
}

// Extend adds the rules to the profile's local file, which reloads the
// profile and restarts the pod when it changes. The agent does the same when
// the rules are removed, leaving the file empty.
func (a *AppArmor) Extend(s modules.Service, _ *pod.Pod, b *modules.Builder) error {
	if lsm := s.Host.Platform.LSM; lsm != bundle.AppArmor {
		return fmt.Errorf("apparmor needs a host enforcing AppArmor; %s enforces %q", s.Host.Name, lsm)
	}
	b.File(bundle.File{
		Path: "/etc/apparmor.d/local/" + a.Profile, Owner: modules.RootOwner, Mode: 0o644, Unit: s.Pod,
		Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/" + a.Profile},
		Parts:   []bundle.Part{bundle.Text(a.Local)},
	})
	return nil
}
