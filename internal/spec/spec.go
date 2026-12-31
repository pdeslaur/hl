// Package spec loads the homelab CUE spec and decodes it into Go structs.
package spec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/inject/embed"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/cue/parser"
	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/bundle"
)

// Spec is the fully-defaulted, validated spec.
type Spec struct {
	Hosts    map[string]Host    `json:"hosts"`
	Networks map[string]Network `json:"networks"`
	// Sidecars are the images services take for the containers hl adds,
	// by sidecar. Services read them from their own options.
	Sidecars map[string]string `json:"sidecars"`
	// NAS is the lab's NFS server and its shares, decoded by the nas provider.
	NAS json.RawMessage `json:"nas,omitempty"`
	// Identity is the lab's SPIRE plane, decoded by the spire provider.
	Identity json.RawMessage `json:"identity,omitempty"`
	// SSO is the lab's single sign-on, which hl.#Lab passes to services'
	// https.auth.
	SSO json.RawMessage `json:"sso,omitempty"`
	// WireGuard is the lab's forwarder tunnels, which hl.#Lab wires.
	WireGuard json.RawMessage `json:"wireguard,omitempty"`
	// HLet is the lab's dashboard and its read-only hosts, which hl.#Lab
	// passes to the dashboard's service.
	HLet json.RawMessage `json:"hlet,omitempty"`
	// Services holds each service's options, decoded by its module.
	Services map[string]json.RawMessage `json:"services"`
	// Workloads holds each non-service workload's options, decoded by its module.
	Workloads map[string]json.RawMessage `json:"workloads"`
}

// Host is a machine hl manages.
type Host struct {
	Platform bundle.Platform `json:"platform"`
	SSH      SSH             `json:"ssh"`
	// Link carries its services' networks, untagged or as <link>.<vlan>.
	Link string `json:"link"`
	// Shims are the untagged networks the host has a shim on.
	Shims []string `json:"shims"`
	// VLANs are the tagged networks the host has a VLAN interface for beyond
	// those its services ask for.
	VLANs []string `json:"vlans"`

	// NAS holds the host's own options for the NAS shares its services use,
	// decoded by the nas provider.
	NAS json.RawMessage `json:"nas,omitempty"`
	// Identity is how the host's SPIRE agent attests, decoded by the spire
	// provider.
	Identity json.RawMessage `json:"identity,omitempty"`
	// Services are those naming the host in their host field, sorted.
	Services []string `json:"-"`
	// Workloads are those naming the host in their host field, sorted.
	Workloads []string `json:"-"`
	// Modules holds module instances by name, decoded by package modules.
	Modules map[string]json.RawMessage `json:"modules"`
}

// IdentityServer returns the service name of the lab's SPIRE server, or ""
// if the lab sets no identity.
func (s *Spec) IdentityServer() string {
	if len(s.Identity) == 0 {
		return ""
	}
	var id struct {
		Server struct {
			Service string `json:"service"`
		} `json:"server"`
	}
	_ = json.Unmarshal(s.Identity, &id)
	return id.Server.Service
}

// DevIDDir returns the spec's DevID directory, defaulting to spire/devid.
func (s *Spec) DevIDDir() string {
	if len(s.Identity) > 0 {
		var id struct {
			DevIDDir string `json:"devidDir"`
		}
		if err := json.Unmarshal(s.Identity, &id); err == nil && id.DevIDDir != "" {
			return id.DevIDDir
		}
	}
	return defaultDevIDDir
}

// Attest returns the host's SPIRE node attestation method ("tpm_devid" or
// "x509pop"), or "" if the host sets no identity.
func (h Host) Attest() string {
	if len(h.Identity) == 0 {
		return ""
	}
	var id struct {
		Attest string `json:"attest"`
	}
	_ = json.Unmarshal(h.Identity, &id)
	return id.Attest
}

// SSH says how to reach a host.
type SSH struct {
	Host string `json:"host"`
	// User is empty to connect as the local user.
	User string `json:"user,omitempty"`
	// Bastion holds the bastion's options, decoded by its provider; empty
	// for a host reached directly.
	Bastion json.RawMessage `json:"bastion,omitempty"`
}

// Network is a network services run on, by its kind: one of them is set.
type Network struct {
	Macvlan *Macvlan  `json:"macvlan,omitempty"`
	Host    *struct{} `json:"host,omitempty"`
}

// Macvlan is a macvlan network on its host's link. VLAN is 0 for the
// untagged LAN.
type Macvlan struct {
	VLAN int `json:"vlan,omitempty"`
	MTU  int `json:"mtu,omitempty"`
}

// HostNames returns the hosts' names, sorted.
func (s *Spec) HostNames() []string {
	return slices.Sorted(maps.Keys(s.Hosts))
}

// Load loads the CUE package in dir, validates it, including the hidden
// fields that hold fleet-wide checks, and decodes it. Fields the Go structs
// don't know are an error, so the schema and the structs can't drift apart.
//
// A spec imports hl's packages from the module embedded in hl, extracted into
// cache. A spec in a CUE module of its own lists github.com/pdeslaur/hl@v0 in
// its deps; hl supplies the module file of a spec with none.
func Load(ctx context.Context, dir, cache string) (*Spec, error) {
	reg, err := newRegistry(hl.CUEModules(), cache)
	if err != nil {
		return nil, err
	}
	// DevIDs from the files hl host devid writes, for hosts setting none: from
	// the default directory, then again from the spec's identity.devidDir if
	// it names another.
	v, err := build(dir, reg, defaultDevIDDir)
	if err != nil {
		return nil, err
	}
	if d, err := v.LookupPath(cue.ParsePath("identity.devidDir")).String(); err == nil && d != defaultDevIDDir {
		if v, err = build(dir, reg, d); err != nil {
			return nil, err
		}
	}
	if err := validate(v); err != nil {
		return nil, fmt.Errorf("validating %s: %s", dir, errors.Details(err, nil))
	}

	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("encoding %s: %s", dir, errors.Details(err, nil))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Spec
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("decoding %s: %w", dir, err)
	}
	if err := s.place(); err != nil {
		return nil, fmt.Errorf("decoding %s: %w", dir, err)
	}
	clog.FromContext(ctx).Debug("loaded spec", "dir", dir, "hosts", len(s.Hosts))
	return &s, nil
}

// build evaluates the CUE package in dir, with the DevIDs in devidDir, under
// dir.
func build(dir string, reg *registry, devidDir string) (cue.Value, error) {
	cfg, err := reg.config(dir)
	if err != nil {
		return cue.Value{}, err
	}
	insts := load.Instances([]string{"."}, cfg)
	if len(insts) != 1 {
		return cue.Value{}, fmt.Errorf("loading %s: expected one CUE instance, got %d", dir, len(insts))
	}
	inst := insts[0]
	if err := inst.Err; err != nil {
		return cue.Value{}, fmt.Errorf("loading %s: %s", dir, errors.Details(err, nil))
	}
	// Files in subdirectories, which join the package at the top.
	if err := addNested(inst, cfg); err != nil {
		return cue.Value{}, fmt.Errorf("loading %s: %s", dir, errors.Details(err, nil))
	}
	// Files hl and its commands write, which join the package as defaults.
	for _, g := range []struct {
		name, what string
		source     func(pkg, dir string) (string, error)
		dir        string
	}{
		{"hl-devids.cue", "DevIDs", devidSource, devidDir},
		{"hl-wireguard.cue", "WireGuard keys", wireguardSource, wireguardDir},
	} {
		src, err := g.source(inst.PkgName, filepath.Join(dir, g.dir))
		if err != nil {
			return cue.Value{}, fmt.Errorf("reading the %s of %s: %w", g.what, dir, err)
		}
		if src == "" {
			continue
		}
		// hl writes these at its own module's language version, whatever the spec's.
		f, err := parser.ParseFile(filepath.Join(dir, g.name), src, parser.Version(reg.hlMod.Language.Version))
		if err != nil {
			return cue.Value{}, fmt.Errorf("reading the %s of %s: %w", g.what, dir, err)
		}
		if err := inst.AddSyntax(f); err != nil {
			return cue.Value{}, fmt.Errorf("reading the %s of %s: %w", g.what, dir, err)
		}
	}

	// Files marked @extern(embed) may embed others, such as a service's config.
	v := cuecontext.New(cuecontext.WithInjection(embed.New())).BuildInstance(inst)
	if err := v.Err(); err != nil {
		return cue.Value{}, fmt.Errorf("evaluating %s: %s", dir, errors.Details(err, nil))
	}
	return v, nil
}

// place fills in each host's services and workloads from their host fields.
func (s *Spec) place() error {
	if err := s.placeAll("service", s.Services, func(h *Host) *[]string { return &h.Services }); err != nil {
		return err
	}
	return s.placeAll("workload", s.Workloads, func(h *Host) *[]string { return &h.Workloads })
}

// placeAll adds each name in all, sorted, to the list that field selects on the
// host its options name. kind is what errors call it: service or workload.
func (s *Spec) placeAll(kind string, all map[string]json.RawMessage, field func(*Host) *[]string) error {
	for _, name := range slices.Sorted(maps.Keys(all)) {
		var opts struct {
			Host string `json:"host"`
		}
		if err := json.Unmarshal(all[name], &opts); err != nil {
			return fmt.Errorf("%s %s: %w", kind, name, err)
		}
		h, ok := s.Hosts[opts.Host]
		if !ok {
			return fmt.Errorf("%s %s: no host %q in the spec", kind, name, opts.Host)
		}
		list := field(&h)
		*list = append(*list, name)
		s.Hosts[opts.Host] = h
	}
	return nil
}

// validate checks that v is concrete, including its top-level hidden fields.
// Value.Validate doesn't descend into a package's hidden fields, so each
// top-level field is validated on its own.
func validate(v cue.Value) error {
	if err := v.Validate(cue.Concrete(true)); err != nil {
		return err
	}
	it, err := v.Fields(cue.Hidden(true))
	if err != nil {
		return err
	}
	var errs errors.Error
	for it.Next() {
		// A definition is a template, concrete only where it's used.
		if it.Selector().IsDefinition() {
			continue
		}
		if err := it.Value().Validate(cue.Concrete(true)); err != nil {
			errs = errors.Append(errs, errors.Promote(err, ""))
		}
	}
	if errs == nil {
		return nil
	}
	return errs
}
