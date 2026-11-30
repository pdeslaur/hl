package pod

import (
	"fmt"
	"maps"
	"path"
	"slices"

	"go.podman.io/podman/v6/pkg/systemd/parser"
	podman "go.podman.io/podman/v6/pkg/systemd/quadlet"
)

// addQuadlet adds lines hl doesn't type to f, by section, sections and
// keys sorted, a key's values in order. A key of the [Container] section
// that hl already sets is refused: its option sets it.
func addQuadlet(f *parser.UnitFile, sections map[string][]Line) error {
	for _, section := range slices.Sorted(maps.Keys(sections)) {
		for _, l := range sections[section] {
			if section == "Container" && f.HasKey(section, l.Key) {
				return fmt.Errorf("quadlet.%s.%s is a key hl sets; use its option", section, l.Key)
			}
		}
		for _, l := range sections[section] {
			f.Add(section, l.Key, l.Value)
		}
	}
	return nil
}

// validate converts the pod's units to the services podman's quadlet
// generator would make of them, as a user's, for its errors: a key it
// doesn't support, or a value it can't parse. The units themselves are
// left as they are.
func validate(files []*parser.UnitFile) error {
	infos := map[string]*podman.UnitInfo{}
	for _, f := range files {
		name, err := podman.GetUnitServiceName(f)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Filename, err)
		}
		info := &podman.UnitInfo{ServiceName: name}
		switch path.Ext(f.Filename) {
		case ".pod":
			info.ResourceName = podman.GetPodResourceName(f)
			info.ContainersToStart = []string{}
		case ".container":
			info.ResourceName = podman.GetContainerResourceName(f)
		}
		infos[f.Filename] = info
	}
	for _, f := range files {
		// Its errors name the unit by its path.
		d := f.Dup()
		d.Filename, d.Path = f.Filename, f.Filename
		var err error
		switch path.Ext(d.Filename) {
		case ".pod":
			_, _, err = podman.ConvertPod(d, infos, true)
		case ".container":
			_, _, err = podman.ConvertContainer(d, infos, true)
		case ".volume":
			_, _, err = podman.ConvertVolume(d, infos, true)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
