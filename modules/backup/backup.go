// Package backup is the concept of backing a service's volumes up: the
// backup facet. Its implementations, such as restic, register as
// backup.<key>.
package backup

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.backup", func() any { return new(Backup) })
}

// Backup mirrors #Backup, a service's backup field, and its implementation.
type Backup struct {
	// Declined is backup: false, the service acknowledging it keeps no
	// backups.
	Declined bool     `json:"-"`
	Exclude  []string `json:"exclude"`
	// Impl backs the service up, named by its key.
	Impl Implementation `json:"-"`
}

// Implementation backs a service up.
type Implementation interface {
	// Back backs up the service's ~/.config and volumes, the pod's named
	// volumes but the excluded ones, which it leaves out.
	Back(s modules.Service, volumes, excluded []string, b *modules.Builder) error
}

// UnmarshalJSON decodes backup: false as a declined backup, and otherwise
// the shared options and the implementation's.
func (b *Backup) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "false" {
		*b = Backup{Declined: true}
		return nil
	}
	type plain Backup
	impl, err := modules.DecodeConcept("backup", data, (*plain)(b))
	if err != nil {
		return err
	}
	return modules.As(impl, &b.Impl, "backup")
}

// Implementation returns what backs the service up, nil when it declines
// backups.
func (b *Backup) Implementation() any { return b.Impl }

// Unbacked returns the volumes no backup holds: none for a service that
// backs up, as excluded ones are meant to be left out, and all for one that
// declines backups.
func (b *Backup) Unbacked(volumes []string) []string {
	if b.Declined {
		return volumes
	}
	return nil
}

// Needs asks for what the implementation needs of its host.
func (b *Backup) Needs() modules.Needs {
	if r, ok := b.Impl.(modules.Requester); ok && !b.Declined {
		return r.Needs()
	}
	return modules.Needs{}
}

// Extend adds nothing: backups read the finished pod.
func (b *Backup) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }

// Finish backs up the pod's named volumes, sidecars' included, such as a
// proxy's certificates, so they aren't issued again, but the excluded ones.
func (b *Backup) Finish(s modules.Service, p *pod.Pod, mb *modules.Builder) error {
	if b.Declined {
		return nil
	}
	for _, v := range b.Exclude {
		if !slices.Contains(p.Volumes(), v) {
			return fmt.Errorf("backup.exclude names %q, which no container mounts", v)
		}
	}
	var volumes []string
	for _, v := range p.Volumes() {
		if !slices.Contains(b.Exclude, v) {
			volumes = append(volumes, v)
		}
	}
	return b.Impl.Back(s, volumes, b.Exclude, mb)
}
