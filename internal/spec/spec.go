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
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// Spec is the fully-defaulted, validated spec.
type Spec struct {
	Hosts    map[string]Host    `json:"hosts"`
	Networks map[string]Network `json:"networks"`
	// Sidecars are the images services take for the containers hl adds,
	// by sidecar. Services read them from their own options.
	Sidecars map[string]string `json:"sidecars"`
	// NAS is the lab's NFS server and its shares. Services read it from
	// their own options.
	NAS json.RawMessage `json:"nas,omitempty"`
	// Identity is the lab's SPIRE, nil without one. Services read it from
	// their own options too.
	Identity *spire.Lab `json:"identity,omitempty"`
	// SSO is the lab's single sign-on, which hl.#Lab passes to services'
	// https.auth.
	SSO json.RawMessage `json:"sso,omitempty"`
	// WireGuard is the lab's forwarder tunnels, which hl.#Lab wires.
	WireGuard json.RawMessage `json:"wireguard,omitempty"`
	// Services holds each service's options, decoded by its module.
	Services map[string]json.RawMessage `json:"services"`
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

	// NAS holds the host's own options for the NAS shares its services use.
	NAS HostNAS `json:"nas"`
	// Identity is how the host's SPIRE agent attests.
	Identity HostIdentity `json:"identity"`
	// Services are those naming the host in their host field, sorted.
	Services []string `json:"-"`
	// Modules holds module instances by name, decoded by package modules.
	Modules map[string]json.RawMessage `json:"modules"`
}

// HostNAS mirrors #Host.nas.
type HostNAS struct {
	// Options replaces the lab's mount options, for shares without their
	// own.
	Options string `json:"options,omitempty"`
	// Tmpfs is a directory of a read-only root to mount a tmpfs on first.
	Tmpfs string `json:"tmpfs,omitempty"`
}

// HostIdentity mirrors #Host.identity.
type HostIdentity struct {
	Attest string       `json:"attest"`
	DevID  *spire.DevID `json:"devid,omitempty"`
	// X509Pop is the certificate of a host attesting with x509pop.
	X509Pop *struct {
		Certificate string `json:"certificate"`
	} `json:"x509pop,omitempty"`
	// Next is a DevID replacing DevID, which only the server reads.
	Next *struct {
		Certificate string `json:"certificate"`
	} `json:"next,omitempty"`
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
	reg, err := newRegistry(hl.CUE, cache)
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
		f, err := parser.ParseFile(filepath.Join(dir, g.name), src)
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

// place fills in each host's services from the services' host fields.
func (s *Spec) place() error {
	for _, name := range slices.Sorted(maps.Keys(s.Services)) {
		var svc struct {
			Host string `json:"host"`
		}
		if err := json.Unmarshal(s.Services[name], &svc); err != nil {
			return fmt.Errorf("service %s: %w", name, err)
		}
		h, ok := s.Hosts[svc.Host]
		if !ok {
			return fmt.Errorf("service %s: no host %q in the spec", name, svc.Host)
		}
		h.Services = append(h.Services, name)
		s.Hosts[svc.Host] = h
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
