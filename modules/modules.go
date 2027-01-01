// Package modules is how hl is extended. A module is a Go package that renders
// part of a host's bundle; its options are defined in CUE next to it. The spec
// composes modules by listing instances under a host's `modules`, and the
// instance's `module` field names the Go module that renders it.
//
// modules/standard lists every module hl knows.
package modules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"text/template"

	"github.com/pdeslaur/hl/bundle"
)

// Module renders one instance. Its fields are the instance's options, decoded
// from the spec with unknown fields rejected.
type Module interface {
	Render(h Host, b *Builder) error
}

// Host is what a module knows about the host it renders for.
type Host struct {
	Name     string
	Platform bundle.Platform
	// Link carries the services' networks: untagged ones directly, VLANs as
	// <link>.<vlan>.
	Link string
}

// Secret is a secret from one of hl's providers, as schema.#Secret.
type Secret struct {
	Op  string `json:"op,omitempty"`
	Env string `json:"env,omitempty"`
}

// IsSet reports whether the secret names one, for options that may hold
// text instead.
func (s Secret) IsSet() bool { return s.Op != "" || s.Env != "" }

// Bundle returns the secret as a bundle holds it, by its provider.
func (s Secret) Bundle() *bundle.Secret {
	if s.Env != "" {
		return &bundle.Secret{Provider: "env", Ref: s.Env}
	}
	return &bundle.Secret{Provider: "op", Ref: s.Op}
}

// HMAC returns the secret replaced by hex(HMAC-SHA256(secret, name)).
func (s Secret) HMAC(name string) *bundle.Secret {
	b := s.Bundle()
	b.HMAC = name
	return b
}

// Strict decodes data into v, rejecting unknown fields.
func Strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Builder collects what one module instance adds to a bundle.
type Builder struct {
	b        *bundle.Bundle
	instance string
	owners   map[string]string // path → instance that added it
	err      error
	// held are units added while holding, added on release.
	held    []bundle.Unit
	holding bool
}

// NewBuilder returns a builder adding to b on behalf of instance. owners is
// shared by every instance of the host, to catch two writing the same path.
func NewBuilder(b *bundle.Bundle, instance string, owners map[string]string) *Builder {
	return &Builder{b: b, instance: instance, owners: owners}
}

// Err reports the first conflict the builder found.
func (b *Builder) Err() error { return b.err }

func (b *Builder) claim(path string) bool {
	if other, ok := b.owners[path]; ok {
		if b.err == nil {
			b.err = fmt.Errorf("%s is added by both %s and %s", path, other, b.instance)
		}
		return false
	}
	b.owners[path] = b.instance
	return true
}

// zypperNames maps the Debian packages modules name to openSUSE's, where they
// differ. An empty name is a package openSUSE doesn't need.
var zypperNames = map[string]string{
	"isc-dhcp-client": "dhcp-client",
	"nfs-common":      "nfs-client",
	"polkitd":         "polkit",
	// openSUSE's udev rules already give /dev/tpmrm0 to tss.
	"tpm-udev": "",
}

// Require adds a program the bundle needs at a version, once.
func (b *Builder) Require(r bundle.Requirement) {
	if !slices.Contains(b.b.Requires, r) {
		b.b.Requires = append(b.b.Requires, r)
	}
}

// Package adds packages the instance needs, by their Debian names, renamed
// for a host installing openSUSE's. Instances and bundles may share them.
func (b *Builder) Package(names ...string) {
	for _, n := range names {
		if b.b.Platform.Packages == bundle.Transactional {
			if z, ok := zypperNames[n]; ok {
				n = z
			}
		}
		if n != "" && !slices.Contains(b.b.Packages, n) {
			b.b.Packages = append(b.b.Packages, n)
		}
	}
}

// User adds a user.
func (b *Builder) User(u bundle.User) {
	if b.claim("user:" + u.Name) {
		b.b.Users = append(b.b.Users, u)
	}
}

// Dir adds a directory.
func (b *Builder) Dir(d bundle.Dir) {
	if b.claim(d.Path) {
		b.b.Dirs = append(b.b.Dirs, d)
	}
}

// File adds a file.
func (b *Builder) File(f bundle.File) {
	if b.claim(f.Path) {
		b.b.Files = append(b.b.Files, f)
	}
}

// Secret adds a podman secret.
func (b *Builder) Secret(s bundle.PodmanSecret) {
	if b.claim("secret:" + s.User + "/" + s.Name) {
		b.b.Secrets = append(b.b.Secrets, s)
	}
}

// Unit adds a unit.
func (b *Builder) Unit(u bundle.Unit) {
	if b.holding {
		b.held = append(b.held, u)
		return
	}
	if b.claim("unit:" + u.Name) {
		b.b.Units = append(b.b.Units, u)
	}
}

// Hold runs f, holding the units it adds until Release, which adds them
// after the units added in between: the agent runs a bundle's units in order.
func (b *Builder) Hold(f func() error) error {
	b.holding = true
	defer func() { b.holding = false }()
	return f()
}

// Release adds the held units.
func (b *Builder) Release() {
	for _, u := range b.held {
		b.Unit(u)
	}
	b.held = nil
}

// RootOwner is the owner of the files and directories a module adds for the
// host itself rather than for a service's user.
const RootOwner = "root:root"

// Templates parses the *.tmpl files of fsys, at its root or in a templates
// subdirectory. Executing one fails on a missing key.
func Templates(fsys fs.FS) *template.Template {
	if sub, err := fs.Sub(fsys, "templates"); err == nil {
		if matches, _ := fs.Glob(sub, "*.tmpl"); len(matches) > 0 {
			return template.Must(template.New("").Option("missingkey=error").ParseFS(sub, "*.tmpl"))
		}
	}
	return template.Must(template.New("").Option("missingkey=error").ParseFS(fsys, "*.tmpl"))
}

// Template adds f, its contents the named template of t executed with data.
func (b *Builder) Template(f bundle.File, t *template.Template, name string, data any) error {
	text, err := Render(t, name, data)
	if err != nil {
		return err
	}
	f.Parts = []bundle.Part{bundle.Text(text)}
	b.File(f)
	return nil
}

// Render executes the named template of t.
func Render(t *template.Template, name string, data any) (string, error) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Needs is what a module asks of its host, in hl's terms rather than a host
// module's: the API between services and the host. hl merges every request
// on a host and renders the host modules providing them, picked by the
// host's platform.
type Needs struct {
	// Podman asks for rootless podman, which every service runs on.
	Podman bool
	// Macvlan asks for macvlans on the host's link: a network namespace of
	// the service's own, its address from DHCP.
	Macvlan bool
	// VLANs asks for VLAN interfaces on the host's link, carrying the
	// macvlans of tagged networks.
	VLANs []VLAN
	// SPIFFE asks for the SPIRE agent, from the lab's identity, for
	// workloads proving a SPIFFE ID: a service's, or a unit of the host's own.
	SPIFFE bool
	// SPIFFEDelegates asks for the SPIRE agent, with its DelegatedIdentity
	// API open to a host module's workload, which gets other workloads'
	// SVIDs through it. A host has one delegate at most. It can act as every
	// workload registered on its host, except admin and downstream ones:
	// ask only on hosts without sensitive services.
	SPIFFEDelegates []SPIFFEDelegate
	// Shares asks for the lab's NAS shares, by name, mounted as the host
	// says, for volumes and backups on them.
	Shares []string
	// Pods asks for service pods to restart once the host mounts again a
	// share their containers mount, as their containers hold the old mount.
	Pods []SharePod
	// Modules asks for host modules of a facet's own, such as the one
	// installing what a backup runs.
	Modules []HostModule
}

// With returns everything n and o ask for. It doesn't check that they
// agree: hl does, merging every request on a host and naming the
// requesters of any two that contradict each other.
func (n Needs) With(o Needs) Needs {
	return Needs{
		Podman:          n.Podman || o.Podman,
		Macvlan:         n.Macvlan || o.Macvlan,
		VLANs:           append(slices.Clip(n.VLANs), o.VLANs...),
		SPIFFE:          n.SPIFFE || o.SPIFFE,
		SPIFFEDelegates: append(slices.Clip(n.SPIFFEDelegates), o.SPIFFEDelegates...),
		Shares:          append(slices.Clip(n.Shares), o.Shares...),
		Pods:            append(slices.Clip(n.Pods), o.Pods...),
		Modules:         append(slices.Clip(n.Modules), o.Modules...),
	}
}

// SPIFFEDelegate is a host module's workload that uses the SPIRE agent's
// DelegatedIdentity API.
type SPIFFEDelegate struct {
	// Workload is the name the module exports the delegate's unit under
	// (schema.#Exports.spiffe.workloads).
	Workload string
	// GID is the group of the unit's user, which alone may open the API's
	// socket: a number, as the group may not exist yet.
	GID int
}

// SharePod is a service whose pod mounts a share of the lab's NAS, by name.
type SharePod struct {
	Share   string
	Service string
}

// VLAN is a tagged interface on the host's link, named <link>.<id>, without
// an address of its own.
type VLAN struct {
	ID  int `json:"id"`
	MTU int `json:"mtu,omitempty"`
}

// HostModule asks for a host module, rendered under its name. A host renders
// each name once: requests for one name must be equal, or merge (Merger).
type HostModule struct {
	Name   string
	Module Module
}

// Merger is a host module that requests for the same name merge into, such
// as one where a request leaving an option unset takes another's.
type Merger interface {
	// Merge returns the module serving both requests, or an error if they
	// contradict each other.
	Merge(other Module) (Module, error)
}

// Requester is a module that asks its host for capabilities.
type Requester interface {
	Needs() Needs
}

// Warner is a module whose options are valid but likely a mistake, such as
// a service whose volumes no backup holds. hl check, hl plan and hl apply
// print its warnings, for the host it renders for.
type Warner interface {
	Warnings(h Host) ([]string, error)
}

// PublicKey declares a private key the host generates and keeps, whose
// public half the agent reports once applied, for hl to write to the spec
// as k.Name.
func (b *Builder) PublicKey(k bundle.PublicKey) {
	b.b.PublicKeys = append(b.b.PublicKeys, k)
}
