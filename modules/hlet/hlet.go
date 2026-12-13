// Package hlet extends a service with an hlet field: what the lab's
// dashboard may do to it. hl.#Lab collects every service's into the
// dashboard's spec.json (#Spec in hlet.cue), and each service asks its host
// for hlet (Host).
package hlet

import (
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

// Extend adds nothing to the service: its actions are the dashboard's to
// read, from spec.json, and its host end is the host's (Needs).
func (h *HLet) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }

// Needs asks for hlet on the service's host, and for the SPIRE agent, which
// gives hlet its SVID.
func (h *HLet) Needs() modules.Needs {
	host := &Host{}
	if h.Host != nil {
		host = h.Host
	}
	return modules.Needs{SPIFFE: true, Modules: []modules.HostModule{{Name: "hlet", Module: host}}}
}
