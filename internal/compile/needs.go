package compile

import (
	"fmt"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
	"github.com/pdeslaur/hl/modules/standard"
)

// instance is a host module to render, by the name it renders as.
type instance struct {
	name   string
	module modules.Module
}

// request is what one requester, a service, asks of its host.
type request struct {
	from  string
	needs modules.Needs
}

// providers returns the host modules providing what the host's services ask
// of it.
func providers(s *spec.Spec, host string) ([]instance, error) {
	h := s.Hosts[host]
	var reqs []request
	for _, name := range h.Services {
		m, err := standard.Modules.Decode(s.Services[name])
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		if r, ok := m.(modules.Requester); ok {
			reqs = append(reqs, request{name, r.Needs()})
		}
	}
	// A shim is on the link, which carries every untagged network.
	var shims []string
	if len(h.Shims) > 0 {
		shims = []string{h.Link}
	}
	return provide(reqs, shims)
}

// provide merges requests and returns the host modules providing them. Two
// requests contradicting each other fail, naming both requesters.
func provide(reqs []request, shims []string) ([]instance, error) {
	var (
		pods, macvlan, backups bool
		report                 *modules.Report
		reporter               string
	)
	for _, r := range reqs {
		pods = pods || r.needs.Podman
		macvlan = macvlan || r.needs.Macvlan
		if r.needs.Restic == nil {
			continue
		}
		backups = true
		if rep := r.needs.Restic.Report; rep != nil {
			if report != nil && *report != *rep {
				return nil, fmt.Errorf("%s and %s report their backups to different places, and share the host's report units", reporter, r.from)
			}
			report, reporter = rep, r.from
		}
	}

	var out []instance
	if pods {
		out = append(out, instance{"podman", &podman.Podman{}})
	}
	if macvlan || len(shims) > 0 {
		out = append(out, instance{"netns", &netns.Netns{Shims: shims}})
	}
	if backups {
		out = append(out, instance{"restic", &restic.Restic{Report: report}})
	}
	return out, nil
}
