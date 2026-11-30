package certs

import (
	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// ACMEDNS mirrors schema.#ACMEDNS: one DNS-01 provider, and how long to
// wait for a challenge's record to propagate.
type ACMEDNS struct {
	Cloudflare         *Cloudflare `json:"cloudflare,omitempty"`
	CloudflareSTS      *struct{}   `json:"cloudflareSTS,omitempty"`
	Generic            *Generic    `json:"generic,omitempty"`
	Resolvers          []string    `json:"resolvers"`
	PropagationDelay   string      `json:"propagationDelay"`
	PropagationTimeout string      `json:"propagationTimeout"`
}

// Cloudflare mirrors schema.#ACMEDNS.cloudflare.
type Cloudflare struct {
	Token modules.Secret `json:"token"`
}

// Generic mirrors schema.#DNSGeneric: a provider by its client's name for
// it, its environment, and its block's lines.
type Generic struct {
	Provider string              `json:"provider"`
	Env      map[string]EnvValue `json:"env"`
	Options  map[string]string   `json:"options"`
}

// EnvValue mirrors schema.#EnvValue: text, or a secret, which HMAC and
// Bcrypt derive another from.
type EnvValue struct {
	Text   string `json:"text,omitempty"`
	Op     string `json:"op,omitempty"`
	Env    string `json:"env,omitempty"`
	HMAC   string `json:"hmac,omitempty"`
	Bcrypt bool   `json:"bcrypt,omitempty"`
}

// IsSecret reports whether the value is a secret rather than text.
func (v EnvValue) IsSecret() bool { return v.Op != "" || v.Env != "" }

// Part returns the value as a part of a file or a podman secret.
func (v EnvValue) Part() bundle.Part {
	if !v.IsSecret() {
		return bundle.Text(v.Text)
	}
	s := modules.Secret{Op: v.Op, Env: v.Env}.Bundle()
	s.HMAC, s.Bcrypt = v.HMAC, v.Bcrypt
	return bundle.Part{Secret: s}
}
