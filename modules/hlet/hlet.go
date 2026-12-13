// Package hlet extends a service with an hlet field: what the lab's
// dashboard may do to it. hl.#Lab collects every service's into the
// dashboard's spec.json (#Spec in hlet.cue).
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
}

// Extend adds nothing to the service: its actions are the dashboard's to
// read, from spec.json, and its host end is the host's (Needs).
func (h *HLet) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }
