// Package sshd has a host's SSH server take keys alone. Its options are
// #SSHD in sshd.cue.
package sshd

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.Register("ssh.sshd", func() any { return new(SSHD) })
}

//go:embed sshd.conf
var conf string

// mldsa offers the ML-DSA host key first, over the crypto policy for host keys alone.
const mldsa = "HostKeyAlgorithms ^ssh-mldsa44-ed25519\n"

// SSHD mirrors #SSHD.
type SSHD struct {
	MLDSAHostKey bool     `json:"mldsaHostKey"`
	AllowUsers   []string `json:"allowUsers,omitempty"`
}

// Render writes a drop-in ahead of the distribution's config, restarting
// the server when it changes; sessions open through it stay up.
func (s *SSHD) Render(h modules.Host, b *modules.Builder) error {
	var unit string
	switch h.Platform.Packages {
	case bundle.Apt:
		unit = "ssh.service"
	case bundle.Transactional:
		unit = "sshd.service"
	default:
		return fmt.Errorf("sshd needs a package manager, which %s's platform doesn't have", h.Name)
	}
	parts := []bundle.Part{bundle.Text(conf)}
	if s.MLDSAHostKey {
		parts = append(parts, bundle.Text(mldsa))
	}
	if len(s.AllowUsers) > 0 {
		parts = append(parts, bundle.Text("AllowUsers "+strings.Join(s.AllowUsers, " ")+"\n"))
	}
	b.File(bundle.File{Path: "/etc/ssh/sshd_config.d/00-hl.conf", Owner: modules.RootOwner, Mode: 0o644, Unit: unit,
		Parts: parts})
	b.Unit(bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: unit, OnChange: bundle.Restart})
	return nil
}
