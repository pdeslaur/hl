// Package service renders a service: its user, network namespace, pod,
// containers, Caddy sidecar, backups and auto-updates. Its options are
// #Service in service.cue.
package service

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/network"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service", func() any { return new(Service) })
}

//go:embed templates/*.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// fileRE and dotsRE are service.cue's checks of the names in files, again: a
// .. segment would place a file, or change a directory's mode, outside
// ~/.config.
var (
	fileRE = regexp.MustCompile(`^([A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+$`)
	dotsRE = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
)

// Service mirrors #Service.
type Service struct {
	Name string `json:"name"`
	// Host renders nothing here: hl.#Lab places the service by it.
	Host       string                  `json:"host"`
	Sidecars   Sidecars                `json:"sidecars"`
	UID        int                     `json:"uid"`
	Network    string                  `json:"network"`
	Net        Network                 `json:"net"`
	Ports      []int                   `json:"ports"`
	Files      map[string]File         `json:"files"`
	Secrets    map[string]PodmanSecret `json:"secrets"`
	TimeZone   string                  `json:"timeZone,omitempty"`
	DNS        []string                `json:"dns,omitempty"`
	Containers map[string]Container    `json:"containers"`
	// Facets are the features set by fields of registered facets, such as
	// mesh, by field name.
	Facets []modules.Facet `json:"-"`
}

// Sidecars mirrors schema.#Sidecars: the images of the containers hl adds.
type Sidecars struct {
	Keybroker string `json:"keybroker"`
	// SpireEntries is the SPIRE server's, which hl.#Lab fills in.
	SpireEntries string `json:"spireEntries"`
}

// Network mirrors schema.#Network: one of its kinds is set.
type Network struct {
	Macvlan *Macvlan  `json:"macvlan,omitempty"`
	Host    *struct{} `json:"host,omitempty"`
}

// Macvlan mirrors schema.#Network.macvlan.
type Macvlan struct {
	VLAN int `json:"vlan,omitempty"`
	MTU  int `json:"mtu,omitempty"`
}

// spiffe reports whether the service has a SPIFFE ID, which its
// workloadidentity gives it.
func (s *Service) spiffe() bool {
	_, ok := modules.Find[*workloadidentity.WorkloadIdentity](s.Facets)
	return ok
}

// Unbacked returns the named volumes no backup holds, which moving the
// service to another host would leave behind: all of them without a facet
// backing it up. They are the finished pod's, which a backup holds.
func (s *Service) Unbacked(h modules.Host) ([]string, error) {
	volumes, err := s.finishedVolumes(h)
	if err != nil {
		return nil, err
	}
	if b, ok := modules.Find[modules.Backer](s.Facets); ok {
		return b.Unbacked(volumes), nil
	}
	return volumes, nil
}

// Warnings warns of named volumes when the service decides nothing about
// backups: neither sets backup nor declines them with backup: false. It also
// warns of a facet exposing a localhost the service relies on being private.
func (s *Service) Warnings(h modules.Host) ([]string, error) {
	var out []string
	if _, ok := modules.Find[modules.Backer](s.Facets); !ok {
		volumes, err := s.finishedVolumes(h)
		if err != nil {
			return nil, err
		}
		if len(volumes) > 0 {
			out = append(out, fmt.Sprintf("service %s: no backup holds volumes %v; set backup, or backup: false", s.Name, volumes))
		}
	}
	if w := s.exposureWarning(); w != "" {
		out = append(out, w)
	}
	return out, nil
}

// exposureWarning warns of a facet exposing every port on localhost, such as
// mesh.tailscale, when that reaches more than a single app: past https's
// sign-in or mtls, to other containers, or to the host's own ports. It
// returns "" otherwise. hl can't see which ports an app opens, so it doesn't
// warn of a single container's.
func (s *Service) exposureWarning() string {
	e, ok := modules.Find[modules.LocalhostExposer](s.Facets)
	if !ok {
		return ""
	}
	var bypassed []string
	if h, ok := modules.Find[*https.HTTPS](s.Facets); ok {
		if h.Auth != nil {
			bypassed = append(bypassed, "https.auth")
		}
		if h.Bearer != nil {
			bypassed = append(bypassed, "https.bearer")
		}
	}
	if _, ok := modules.Find[*mtls.MTLS](s.Facets); ok {
		bypassed = append(bypassed, "mtls")
	}
	// A oneshot container exits, so it leaves no port open.
	var apps []string
	for _, name := range slices.Sorted(maps.Keys(s.Containers)) {
		if !s.Containers[name].Oneshot {
			apps = append(apps, name)
		}
	}
	host := s.Net.Host != nil
	if len(bypassed) == 0 && len(apps) < 2 && !host {
		return ""
	}

	x := e.LocalhostExposure()
	owner := "pod"
	if host {
		owner = "host"
	}
	w := fmt.Sprintf("service %s: %s exposes every localhost port of the %s to %s", s.Name, x.By, owner, x.To)
	if len(apps) > 1 {
		w += fmt.Sprintf(", including those of containers %v", apps)
	}
	if len(bypassed) > 0 {
		w += ", bypassing " + strings.Join(bypassed, " and ")
	}
	return w + "; " + x.Fix
}

// finishedVolumes returns the named volumes of the service's pod on h once
// every facet has extended and finished it: its containers', and those
// facets add, such as a proxy's certificates. It builds the pod as Render
// does, into a bundle of its own.
func (s *Service) finishedVolumes(h modules.Host) ([]string, error) {
	r := renderer{b: modules.NewBuilder(&bundle.Bundle{}, s.Name, map[string]string{}), h: h, p: s.paths(h), owner: s.Name + ":" + s.Name}
	pd := &pod.Pod{Name: s.Name, TimeZone: s.TimeZone}
	if err := s.buildPod(&r, pd); err != nil {
		return nil, err
	}
	if r.err != nil {
		return nil, r.err
	}
	return pd.Volumes(), nil
}

// File mirrors an entry of #Service.files: text, or parts joining text and
// secrets.
type File struct {
	Text  string
	Parts []SecretPart
	// NoRestart leaves the pod running when the file changes: the app
	// watches it.
	NoRestart bool
	// Executable writes it 0755 rather than 0644: a script the container runs.
	Executable bool
}

// UnmarshalJSON decodes a string, or an object holding text or parts and
// restart and executable.
func (f *File) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &f.Text); err == nil {
		return nil
	}
	v := struct {
		Text       string       `json:"text"`
		Parts      []SecretPart `json:"parts"`
		Restart    *bool        `json:"restart"`
		Executable bool         `json:"executable"`
	}{}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	f.Text, f.Parts = v.Text, v.Parts
	f.NoRestart = v.Restart != nil && !*v.Restart
	f.Executable = v.Executable
	return nil
}

func (f File) parts() ([]bundle.Part, error) {
	if f.Parts == nil {
		return []bundle.Part{bundle.Text(f.Text)}, nil
	}
	return bundleParts(f.Parts)
}

// paths are the names and locations derived from the service's name and uid.
type paths struct {
	Name, Host                   string
	UID                          int
	Home, Config                 string
	SystemdDir, QuadletDir       string
	PIDFile, NetnsDir, Ready     string
	NetNS, UTSNS, PinScript      string
	Network, Iface, Parent, MAC  string
	NetworkService, DHCPService  string
	BindService                  string
	DHCPScript, Shim             string
	ReadyService, ReadyPath, Pod string
}

func (s *Service) paths(h modules.Host) paths {
	// The user writes the PID file. Root pins the namespaces it names into
	// NetnsDir, which root owns, and only ever enters them by those paths.
	dir := "/run/hl/" + s.Name
	p := paths{
		Name:           s.Name,
		Host:           h.Name,
		UID:            s.UID,
		Home:           "/home/" + s.Name,
		Config:         "/home/" + s.Name + "/.config",
		SystemdDir:     "/home/" + s.Name + "/.config/systemd/user",
		QuadletDir:     "/home/" + s.Name + "/.config/containers/systemd",
		PIDFile:        fmt.Sprintf("/run/user/%d/netns-%s.pid", s.UID, s.Name),
		NetnsDir:       dir,
		NetNS:          dir + "/net",
		UTSNS:          dir + "/uts",
		Ready:          dir + "/ready",
		PinScript:      netns.PinScript,
		Network:        s.Network,
		Iface:          "eth0",
		Parent:         h.Link,
		MAC:            fmt.Sprintf("b2:3f:d8:00:%02d:%02d", s.UID/100, s.UID%100),
		NetworkService: fmt.Sprintf("network-%s-%s.service", s.Name, s.Network),
		DHCPService:    fmt.Sprintf("dhcp-%s-%s.service", s.Name, s.Network),
		BindService:    s.Name + "-netns-bind.service",
		DHCPScript:     netns.DHCPScript,
		// A shim on the link, if the host has one, routes the host to the
		// service: the link alone can't. A VLAN's services are reached
		// through the router.
		Shim:         netns.Shim(h.Link),
		ReadyService: s.Name + "-network-ready.service",
		ReadyPath:    s.Name + "-network-ready.path",
		Pod:          s.Name + "-pod.service",
	}
	if m := s.Net.Macvlan; m != nil && m.VLAN != 0 {
		p.Iface = fmt.Sprintf("eth%d", m.VLAN)
		p.Parent = fmt.Sprintf("%s.%d", h.Link, m.VLAN)
		p.Shim = ""
	}
	return p
}

// Needs asks for podman, a macvlan on a macvlan network, the NAS shares its
// volumes and facets use, its pod's restart once a share its volumes use is
// mounted again, and what its facets ask for, such as what its backup runs.
func (s *Service) Needs() modules.Needs {
	n := modules.Needs{Podman: true, Macvlan: s.Net.Macvlan != nil}
	if m := s.Net.Macvlan; m != nil && m.VLAN != 0 {
		n.VLANs = []modules.VLAN{{ID: m.VLAN, MTU: m.MTU}}
	}
	n = n.With(modules.NeedsOf(s.Facets))
	for _, r := range s.shares() {
		n.Shares = append(n.Shares, r.Share)
	}
	for _, share := range s.volumeShares() {
		n.Pods = append(n.Pods, modules.SharePod{Share: share, Service: s.Name})
	}
	return n
}

// Render adds everything the service needs on the host.
//
// Units start in this order: the user's netns holder, the system units
// moving a macvlan into it and running DHCP, then the pod, which waits for
// the namespace to be ready. A change to a quadlet file or the Caddyfile
// restarts the pod; a change to the network or DHCP unit restarts that unit,
// which re-creates the macvlan inside the same namespace.
func (s *Service) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("services run under systemd; %s uses %s", h.Name, h.Platform.Init)
	}
	if err := s.checkNames(h); err != nil {
		return err
	}
	if err := s.checkNetwork(); err != nil {
		return err
	}
	if err := s.checkFiles(); err != nil {
		return err
	}
	macvlan := s.Net.Macvlan != nil
	p := s.paths(h)
	r := renderer{b: b, h: h, p: p, owner: s.Name + ":" + s.Name}
	userMgr := bundle.Manager{Init: bundle.Systemd, User: s.Name}
	systemMgr := bundle.Manager{Init: bundle.Systemd}

	// dhclient configures the service's macvlan.
	b.Package("podman")
	b.Require(podman.Requirement)
	if macvlan {
		b.Package("isc-dhcp-client")
	}
	b.User(bundle.User{Name: s.Name, UID: s.UID, GID: s.UID, Home: p.Home, Shell: "/bin/bash", Linger: true})
	// The home holds files with secrets, readable by anyone who can reach
	// them, so only the user enters it. Containers don't need to: the runtime
	// sets up their bind mounts as the user.
	b.Dir(bundle.Dir{Path: p.Home, Owner: r.owner, Mode: 0o700})
	for _, d := range []string{
		p.Config,
		p.Config + "/systemd",
		p.SystemdDir,
		p.Config + "/containers",
		p.QuadletDir,
		p.SystemdDir + "/podman-auto-update.timer.d",
		p.SystemdDir + "/podman-auto-update.service.d",
	} {
		b.Dir(bundle.Dir{Path: d, Owner: r.owner, Mode: 0o755})
	}

	if macvlan {
		// The network namespace, held by the user's manager.
		r.template(p.SystemdDir+"/netns-"+s.Name+".service", "netns.service.tmpl", "", &userMgr)
		r.template(p.SystemdDir+"/"+p.ReadyPath, "network-ready.path.tmpl", "", &userMgr)
		r.template(p.SystemdDir+"/"+p.ReadyService, "network-ready.service.tmpl", "", &userMgr)

		// Its macvlan and DHCP client, run by the system manager.
		r.system("/etc/systemd/system/"+p.NetworkService, "network.service.tmpl", p.NetworkService, &systemMgr)
		r.system("/etc/systemd/system/"+p.DHCPService, "dhcp.service.tmpl", p.DHCPService, &systemMgr)
		r.system("/etc/systemd/system/"+p.BindService, "netns-bind.service.tmpl", "", &systemMgr)
	}
	// The pod, its sidecars and its facets.
	pd := &pod.Pod{Name: s.Name, TimeZone: s.TimeZone}
	if err := s.buildPod(&r, pd); err != nil {
		return err
	}

	// Files for the containers, then the pod and its containers.
	fileDirs := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		f := s.Files[name]
		parts, err := f.parts()
		if err != nil {
			return fmt.Errorf("%s: file %s: %w", s.Name, name, err)
		}
		if dir, _, ok := strings.Cut(name, "/"); ok && !fileDirs[dir] {
			fileDirs[dir] = true
			b.Dir(bundle.Dir{Path: p.Config + "/" + dir, Owner: r.owner, Mode: 0o755})
		}
		unit := p.Pod
		if f.NoRestart {
			unit = ""
		}
		mode := bundle.Mode(0o644)
		if f.Executable {
			mode = 0o755
		}
		b.File(bundle.File{Path: p.Config + "/" + name, Owner: r.owner, Mode: mode, Unit: unit, Parts: parts})
	}
	for _, name := range slices.Sorted(maps.Keys(s.Secrets)) {
		// The fetch unit writes derived secrets; see renderFetch.
		if s.Secrets[name].derived() {
			continue
		}
		parts, err := s.Secrets[name].parts()
		if err != nil {
			return fmt.Errorf("%s: secret %s: %w", s.Name, name, err)
		}
		b.Secret(bundle.PodmanSecret{User: s.Name, Name: name, Unit: p.Pod, Parts: parts})
	}
	if err := s.writePod(&r, pd, &userMgr); err != nil {
		return err
	}

	r.template(p.SystemdDir+"/podman-auto-update.timer.d/schedule.conf", "auto-update.conf.tmpl", "podman-auto-update.timer", &userMgr)
	r.template(p.SystemdDir+"/podman-auto-update.service.d/retry.conf", "auto-update-retry.conf.tmpl", "", &userMgr)
	if r.err != nil {
		return r.err
	}

	var units []bundle.Unit
	if macvlan {
		units = append(units, []bundle.Unit{
			{Manager: userMgr, Name: "netns-" + s.Name + ".service", OnChange: bundle.Start, Enable: true},
			{Manager: userMgr, Name: p.ReadyPath, OnChange: bundle.Start, Enable: true},
			{Manager: systemMgr, Name: p.NetworkService, OnChange: bundle.Restart, Enable: true},
			{Manager: systemMgr, Name: p.DHCPService, OnChange: bundle.Restart, Enable: true},
		}...)
		// Fails until the holder and DHCP are up; the ready path waits for it.
		units = append(units, bundle.Unit{Manager: systemMgr, Name: p.BindService, OnChange: bundle.Start, Enable: true, IgnoreFailure: true})
	}
	units = append(units, []bundle.Unit{
		// Quadlet generates the pod's unit; its [Install] section enables it.
		{Manager: userMgr, Name: p.Pod, OnChange: bundle.Restart, Main: true},
		{Manager: userMgr, Name: "podman-auto-update.timer", OnChange: bundle.Restart, Enable: true},
	}...)
	for _, c := range r.containers {
		units = append(units, bundle.Unit{Manager: userMgr, Name: c, OnChange: bundle.Restart, PartOf: p.Pod})
	}
	for _, u := range units {
		b.Unit(u)
	}
	b.Release()
	return nil
}

// renderer adds files, keeping the first error.
type renderer struct {
	b     *modules.Builder
	h     modules.Host
	p     paths
	owner string
	// containers are the units of the pod's containers.
	containers []string
	err        error
}

// fail keeps err unless the renderer already failed.
func (r *renderer) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *renderer) file(path, owner, text, unit string, reloads *bundle.Manager, parts ...bundle.Part) {
	if len(parts) == 0 {
		parts = []bundle.Part{bundle.Text(text)}
	}
	r.b.File(bundle.File{Path: path, Owner: owner, Mode: 0o644, Unit: unit, Reloads: reloads, Parts: parts})
}

func (r *renderer) template(path, name, unit string, reloads *bundle.Manager) {
	r.templateAs(path, name, r.owner, unit, reloads)
}

func (r *renderer) system(path, name, unit string, reloads *bundle.Manager) {
	r.templateAs(path, name, modules.RootOwner, unit, reloads)
}

func (r *renderer) templateAs(path, name, owner, unit string, reloads *bundle.Manager) {
	text, err := modules.Render(tmpl, name, r.p)
	if err != nil {
		r.fail(err)
		return
	}
	r.file(path, owner, text, unit, reloads)
}

// These match what #Service accepts. nameRE is a service's name, and wordRE,
// other than what dotsRE matches, a network's or a container's.
var (
	nameRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$`)
	wordRE     = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	svidPathRE = regexp.MustCompile(`^/[^:\pZ\p{Cc}]*$`)
)

// checkNames checks the names and paths that Render puts in paths, units and
// commands the host uses as root, h's link included on a macvlan.
func (s *Service) checkNames(h modules.Host) error {
	validWord := func(w string) bool { return wordRE.MatchString(w) && !dotsRE.MatchString(w) }
	if !nameRE.MatchString(s.Name) {
		return fmt.Errorf("service name %q isn't up to 32 letters, digits, \"_\", \".\" and \"-\", starting with a letter or digit", s.Name)
	}
	if s.Network != "" && !validWord(s.Network) {
		return fmt.Errorf("%s: network %q isn't a name of letters, digits, \"_\", \".\" and \"-\", other than \".\" and \"..\"", s.Name, s.Network)
	}
	for _, n := range s.containerNames() {
		if !validWord(n) {
			return fmt.Errorf("%s: container %q isn't a name of letters, digits, \"_\", \".\" and \"-\", other than \".\" and \"..\"", s.Name, n)
		}
		if j := s.Containers[n].JWTSVID; j != nil && !svidPathRE.MatchString(j.Path) {
			return fmt.Errorf("%s: container %s: jwtSVID.path %q isn't an absolute path without \":\", whitespace or control characters", s.Name, n, j.Path)
		}
	}
	if m := s.Net.Macvlan; m != nil {
		var vlans []modules.VLAN
		if m.VLAN != 0 {
			vlans = []modules.VLAN{{ID: m.VLAN, MTU: m.MTU}}
		}
		if err := network.Check(h, vlans); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

// checkNetwork checks that the service's ports suit its network. On a
// macvlan, every port is the service's own, and on the host's network every
// port is the host's: there is nothing to publish. A facet needing the
// namespace only a macvlan has refuses the others itself
// (modules.Service.RequireNamespace).
func (s *Service) checkNetwork() error {
	switch {
	case s.Network == "":
	case s.Net.Macvlan != nil:
		if len(s.Ports) > 0 {
			return fmt.Errorf("%s: ports are published on podman's default network; on network %s, every port is the service's own", s.Name, s.Network)
		}
	case s.Net.Host != nil:
		if len(s.Ports) > 0 {
			return fmt.Errorf("%s: ports are published on podman's default network; on network %s, the host's, every port is the host's", s.Name, s.Network)
		}
	default:
		return fmt.Errorf("%s: network %s has no kind", s.Name, s.Network)
	}
	return nil
}

// checkFiles checks that the names in files stay in ~/.config.
func (s *Service) checkFiles() error {
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		if !fileRE.MatchString(name) || dotsRE.MatchString(name) {
			return fmt.Errorf("%s: file %q isn't named <file> or <dir>/<file>, without . or .. segments", s.Name, name)
		}
	}
	return nil
}

// UnmarshalJSON decodes a service, its facets from the fields of registered
// facets, rejecting unknown fields.
func (s *Service) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var facets []modules.Facet
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		f, ok := modules.NewFacet(name)
		if !ok {
			continue
		}
		if err := modules.Strict(fields[name], f); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		facets = append(facets, f)
		delete(fields, name)
	}
	rest, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	type plain Service
	if err := modules.Strict(rest, (*plain)(s)); err != nil {
		return err
	}
	s.Facets = facets
	return nil
}
