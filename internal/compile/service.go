package compile

import (
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup"
)

// Warnings returns the warnings of the services' modules, by service.
func Warnings(s *spec.Spec, services []string) ([]string, error) {
	return warningsFor(s, "service", services, service)
}

// WorkloadWarnings returns the warnings of the workloads' modules, by workload.
func WorkloadWarnings(s *spec.Spec, workloads []string) ([]string, error) {
	return warningsFor(s, "workload", workloads, workload)
}

// warningsFor returns the warnings of the modules of the named services or
// workloads, as kind says, which decode decodes.
func warningsFor(s *spec.Spec, kind string, names []string, decode func(*spec.Spec, string) (modules.Module, modules.Host, error)) ([]string, error) {
	var out []string
	for _, name := range names {
		m, h, err := decode(s, name)
		if err != nil {
			return nil, err
		}
		w, ok := m.(modules.Warner)
		if !ok {
			continue
		}
		warnings, err := w.Warnings(h)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", kind, name, err)
		}
		out = append(out, warnings...)
	}
	return out, nil
}

// unbacker is a service whose named volumes a backup may not hold.
type unbacker interface {
	Unbacked(h modules.Host) ([]string, error)
}

// Unbacked returns the service's named volumes that no backup holds, which
// moving it to another host would leave behind: its containers', and those
// its facets add.
func Unbacked(s *spec.Spec, name string) ([]string, error) {
	m, h, err := service(s, name)
	if err != nil {
		return nil, err
	}
	u, ok := m.(unbacker)
	if !ok {
		return nil, nil
	}
	volumes, err := u.Unbacked(h)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	return volumes, nil
}

// UsesSPIFFE reports whether the service asks its host for the SPIRE agent.
func UsesSPIFFE(s *spec.Spec, name string) (bool, error) {
	m, _, err := service(s, name)
	if err != nil {
		return false, err
	}
	r, ok := m.(modules.Requester)
	return ok && r.Needs().SPIFFE, nil
}

// HasBackupData reports whether the compiled service bundle backs up volumes,
// indicated by the presence of its restore unit template.
func HasBackupData(b *bundle.Bundle) bool {
	return slices.ContainsFunc(b.Files, func(f bundle.File) bool {
		return f.Path == backup.RestoreUnitFile(b.Scope)
	})
}

// BackupUnit returns the unit backing up the service's volumes and ~/.config.
func BackupUnit(service string) bundle.Unit {
	return backup.BackupUnit(service)
}

// RestoreUnit returns the unit restoring the service's backed-up volumes from
// snapshot ("latest" or a snapshot ID).
func RestoreUnit(service, snapshot string) bundle.Unit {
	return backup.RestoreUnit(service, snapshot)
}
