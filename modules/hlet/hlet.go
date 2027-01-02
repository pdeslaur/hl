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

// Extend adds nothing: the actions read the finished pod.
func (h *HLet) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }

// Finish adds, for each of the service's actions, a root unit running it,
// hl-<action>@<service>.service, and the rule letting hlet start it. If the
// service allows restart, it adds the same for restarting each of the pod's
// long-running containers, sidecars included:
// hl-restart@<service>:<container>.service. A one-shot has none: restarting the
// key broker's fetch, which the pod requires, would restart the whole pod.
func (h *HLet) Finish(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	for _, action := range slices.Compact(slices.Sorted(slices.Values(h.Actions))) {
		if err := addAction(s, b, action, ""); err != nil {
			return err
		}
	}
	if !slices.Contains(h.Actions, "restart") {
		return nil
	}
	for _, c := range p.Containers() {
		if c.Oneshot {
			continue
		}
		if err := addAction(s, b, "restart", c.Name); err != nil {
			return err
		}
	}
	return nil
}

// addAction adds a root unit running action on the service, or on its container
// if that's set, and a polkit rule letting hlet start that unit. Both are the
// service's, not the host's, so that a rule never comes without its unit's
// file, nor outlives it: without the file, the rule would let hlet create a root
// unit of that name with a command of its own, which systemd asks polkit about
// in the same words. The agent writes files in the order they're added, and
// removes a rule before its unit (actionRule in internal/agent).
func addAction(s modules.Service, b *modules.Builder, action, container string) error {
	system := bundle.Manager{Init: bundle.Systemd}
	name := fmt.Sprintf("hl-%s@%s", action, s.Name)
	if container != "" {
		// Containers of two services can share a name, as a-b-c is both a's b-c
		// and a-b's c. No service's name holds a colon, so this one is unique.
		name += ":" + container
	}
	unit := name + ".service"
	if err := b.Template(bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Reloads: &system},
		tmpl, "hl-action.service.tmpl", map[string]string{
			"Agent":     s.Host.Platform.AgentLink(),
			"State":     s.Host.Platform.StateDir,
			"Action":    action,
			"Service":   s.Name,
			"Container": container,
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
	return b.Template(bundle.File{Path: "/etc/polkit-1/rules.d/50-" + name + ".rules", Owner: modules.RootOwner, Mode: 0o644},
		tmpl, "hl-action.rules.tmpl", data)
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
