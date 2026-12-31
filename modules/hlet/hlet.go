// Package hlet extends a service with an hlet field: what the lab's
// dashboard may do to it. hl.#Lab collects every service's into the
// dashboard's spec.json (#Spec in hlet.cue), and each service asks its host
// for hlet (Host).
package hlet

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.hlet", func() any { return new(HLet) })
}

// HLet mirrors a service's hlet field.
type HLet struct {
	Actions []string `json:"actions"`
	// Host is hlet on the service's host, as the lab's hlet sets it; nil
	// without the lab's identity, which hl.#Lab refuses.
	Host *Host `json:"host,omitempty"`
}

// Extend adds, for each of the service's actions, a root unit running it,
// hl-<action>@<service>.service, and a polkit rule letting hlet start that
// unit. Both are the service's, not the host's, so that a rule never comes
// without its unit's file, nor outlives it: without the file, the rule would
// let hlet create a root unit of that name with a command of its own, which
// systemd asks polkit about in the same words. The agent writes files in the
// order they're added, and removes a rule before its unit (actionRule in
// internal/agent).
func (h *HLet) Extend(s modules.Service, _ *pod.Pod, b *modules.Builder) error {
	system := bundle.Manager{Init: bundle.Systemd}
	for _, action := range slices.Compact(slices.Sorted(slices.Values(h.Actions))) {
		name := fmt.Sprintf("hl-%s@%s", action, s.Name)
		unit := name + ".service"
		if err := b.Template(bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Reloads: &system},
			tmpl, "hl-action.service.tmpl", map[string]string{
				"Agent":   s.Host.Platform.AgentLink(),
				"State":   s.Host.Platform.StateDir,
				"Action":  action,
				"Service": s.Name,
			}); err != nil {
			return err
		}
		data := map[string]string{}
		for k, v := range map[string]string{"User": user, "Unit": unit} {
			js, err := json.Marshal(v)
			if err != nil {
				return err
			}
			data[k] = string(js)
		}
		// Before 90-default-privs.rules, which answers for every user on
		// openSUSE: the first rule to answer wins.
		if err := b.Template(bundle.File{Path: "/etc/polkit-1/rules.d/50-" + name + ".rules", Owner: modules.RootOwner, Mode: 0o644},
			tmpl, "hl-action.rules.tmpl", data); err != nil {
			return err
		}
	}
	return nil
}

// Needs asks for hlet on the service's host, and for the SPIRE agent, which
// gives hlet its SVID.
func (h *HLet) Needs() modules.Needs {
	host := &Host{}
	if h.Host != nil {
		host = h.Host
	}
	return modules.Needs{SPIFFE: true, Modules: []modules.HostModule{{Name: "hlet", Module: host}}}
}
