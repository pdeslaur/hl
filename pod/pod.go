// Package pod is a service's pod: its containers, its named volumes and the
// pod itself, rendered as quadlet units for the service's rootless podman.
// Modules adding to a service change its Pod; the Pod renders its units.
package pod

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"go.podman.io/podman/v6/pkg/systemd/parser"
)

// Line is one key of a unit file section. Repeated keys are repeated Lines.
type Line struct{ Key, Value string }

// Pod is a service's pod and the quadlet units around it.
type Pod struct {
	// Name names the pod, <Name>.pod, and prefixes its volumes.
	Name string
	// TimeZone, if set, is every container's TZ.
	TimeZone string
	// Network is the pod's Network= key: podman's default when empty.
	Network string
	// Unit is the pod's [Unit] section; Keys its [Pod] section, after
	// Network and PodName.
	Unit, Keys []Line

	units []quadlet
}

// quadlet is a container or a named volume, in the order added.
type quadlet struct {
	container *Container
	volume    string
}

// Health is a container's health check.
type Health struct {
	Cmd         string `json:"cmd"`
	Interval    string `json:"interval,omitempty"`
	Timeout     string `json:"timeout,omitempty"`
	StartPeriod string `json:"startPeriod,omitempty"`
	Retries     int    `json:"retries,omitempty"`
}

// Container is a container quadlet: the [Container] keys hl sets, rendered
// in the order podman-systemd.unit(5) documents them, and the extra lines of
// its [Unit] and [Service] sections.
type Container struct {
	// Name is the container's name and its unit's, <Name>.service.
	Name string
	// Detached keeps the container out of the pod and out of
	// default.target: something else pulls it in.
	Detached bool

	Image, AutoUpdate, Entrypoint, Exec, Group string
	Notify, User, RestartSec, Network, Pull    string
	AddCapability, AddDevice, DropCapability   []string
	Environment, EnvironmentFile               []string
	Mount, Secret, Sysctl, Volume              []string
	Health                                     *Health
	NoNewPrivileges, Oneshot                   bool
	// Relabel marks its bind mounts for SELinux relabeling, :z: a facet
	// adding one follows it.
	Relabel     bool
	StopTimeout int

	// Unit is the [Unit] section; Service lines follow the restart policy.
	Unit, Service []Line
	// Quadlet holds lines hl doesn't type, by section, such as
	// Container: ShmSize=1g, each added after hl's own. A [Container] key
	// hl sets is refused: its option sets it.
	Quadlet map[string][]Line
}

// Add adds a container.
func (p *Pod) Add(c *Container) { p.units = append(p.units, quadlet{container: c}) }

// Volume adds the named volume name, which podman holds as VolumeName and
// containers mount by VolumeUnit.
func (p *Pod) Volume(name string) { p.units = append(p.units, quadlet{volume: name}) }

// VolumeName returns the podman volume holding the named volume of the pod
// called pod.
func VolumeName(pod, volume string) string { return pod + "-" + volume }

// VolumeUnit returns the quadlet a container mounts the named volume of the
// pod called pod by.
func VolumeUnit(pod, volume string) string { return VolumeName(pod, volume) + ".volume" }

// Volumes returns the names of the named volumes, in the order added.
func (p *Pod) Volumes() []string {
	var names []string
	for _, q := range p.units {
		if q.container == nil {
			names = append(names, q.volume)
		}
	}
	return names
}

// Containers returns the containers, in the order added.
func (p *Pod) Containers() []*Container {
	var cs []*Container
	for _, q := range p.units {
		if q.container != nil {
			cs = append(cs, q.container)
		}
	}
	return cs
}

// Container returns the container named name, or nil.
func (p *Pod) Container(name string) *Container {
	for _, q := range p.units {
		if q.container != nil && q.container.Name == name {
			return q.container
		}
	}
	return nil
}

// Quadlet is a rendered unit file.
type Quadlet struct {
	// File is its name, such as web-app.container.
	File string
	Text string
	// Container is the container's unit, such as web-app.service; empty for
	// the pod and its volumes.
	Container string
}

// Render renders the pod, then its volumes and containers in the order
// added.
func (p *Pod) Render() ([]Quadlet, error) {
	seen := map[string]bool{}
	for _, q := range p.units {
		file := VolumeUnit(p.Name, q.volume)
		if q.container != nil {
			file = q.container.Name + ".container"
		}
		if seen[file] {
			return nil, fmt.Errorf("%s is added twice", file)
		}
		seen[file] = true
	}
	var keys lines
	keys.add("Network", p.Network)
	keys.add("PodName", p.Name)
	keys = append(keys, p.Keys...)
	files := []*parser.UnitFile{unitFile(p.Name+".pod", p.Unit, "Pod", keys, nil, true)}
	out := []Quadlet{{File: p.Name + ".pod"}}
	for _, q := range p.units {
		if q.container == nil {
			unit := VolumeUnit(p.Name, q.volume)
			files = append(files, unitFile(unit, nil, "Volume", []Line{{"VolumeName", VolumeName(p.Name, q.volume)}}, nil, true))
			out = append(out, Quadlet{File: unit})
			continue
		}
		c := q.container
		f := unitFile(c.Name+".container", c.Unit, "Container", p.keys(c), c.service(), !c.Detached)
		if err := addQuadlet(f, c.Quadlet); err != nil {
			return nil, fmt.Errorf("container %s: %w", c.Name, err)
		}
		files = append(files, f)
		out = append(out, Quadlet{File: c.Name + ".container", Container: c.Name + ".service"})
	}
	if err := validate(files); err != nil {
		return nil, err
	}
	for i, f := range files {
		text, err := f.ToString()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Filename, err)
		}
		out[i].Text = text
	}
	return out, nil
}

// unitFile builds the unit named file: its [Unit] section, the main one,
// its [Service] section and, if wanted, an [Install] section enabling it in
// default.target. Empty sections are left out.
func unitFile(file string, unit []Line, section string, main, service []Line, wanted bool) *parser.UnitFile {
	f := parser.NewUnitFile()
	f.Filename = file
	add := func(group string, lines []Line) {
		for _, l := range lines {
			f.Add(group, l.Key, l.Value)
		}
	}
	add("Unit", unit)
	add(section, main)
	add("Service", service)
	if wanted {
		f.Add("Install", "WantedBy", "default.target")
	}
	return f
}

// keys returns the container's [Container] section.
func (p *Pod) keys(c *Container) []Line {
	var l lines
	env := c.Environment
	if p.TimeZone != "" {
		env = append([]string{QuoteEnv("TZ=" + p.TimeZone)}, env...)
	}
	l.add("Image", c.Image)
	l.add("AddCapability", c.AddCapability...)
	l.add("AddDevice", c.AddDevice...)
	if c.AutoUpdate != "off" {
		l.add("AutoUpdate", c.AutoUpdate)
	}
	l.add("ContainerName", c.Name)
	l.add("DropCapability", c.DropCapability...)
	l.add("Entrypoint", c.Entrypoint)
	l.add("Environment", env...)
	l.add("EnvironmentFile", c.EnvironmentFile...)
	l.add("Exec", c.Exec)
	l.add("Group", c.Group)
	if h := c.Health; h != nil {
		l.add("HealthCmd", h.Cmd)
		l.add("HealthInterval", h.Interval)
		if h.Retries > 0 {
			l.add("HealthRetries", strconv.Itoa(h.Retries))
		}
		l.add("HealthStartPeriod", h.StartPeriod)
		l.add("HealthTimeout", h.Timeout)
	}
	l.add("Mount", c.Mount...)
	l.add("Network", c.Network)
	if c.NoNewPrivileges {
		l.add("NoNewPrivileges", "true")
	}
	l.add("Notify", c.Notify)
	if !c.Detached {
		l.add("Pod", p.Name+".pod")
	}
	// A registry image is pulled when the container starts if the registry
	// has a newer one, rather than waiting for the auto-update timer; podman
	// starts the local image when the registry can't be reached.
	pull := c.Pull
	if c.AutoUpdate == "registry" {
		pull = "newer"
	}
	l.add("Pull", pull)
	l.add("Secret", c.Secret...)
	if c.StopTimeout > 0 {
		l.add("StopTimeout", strconv.Itoa(c.StopTimeout))
	}
	for _, s := range c.Sysctl {
		l.add("Sysctl", quoteWord(s))
	}
	l.add("User", c.User)
	l.add("Volume", c.Volume...)
	return l
}

// defaultRestartSec spaces a container's restarts beyond systemd's start
// limit, 5 starts in 10s: a container that exits while what it needs is
// down, such as a callee restarting on another host, keeps retrying until
// it's back rather than failing for good within a second.
const defaultRestartSec = "5s"

// service returns the container's [Service] section: restarted always,
// every RestartSec or defaultRestartSec, or done once it exits successfully,
// until the pod stops, then its own lines.
func (c *Container) service() []Line {
	s := []Line{{"Restart", "always"}, {"RestartSec", cmp.Or(c.RestartSec, defaultRestartSec)}}
	if c.Oneshot {
		s = []Line{{"Type", "oneshot"}, {"RemainAfterExit", "yes"}}
	}
	return append(s, c.Service...)
}

// QuoteEnv quotes an environment entry for an Environment= line when it holds
// whitespace, quotes or backslashes, escaping the backslashes and double
// quotes: unquoted, a space separates two entries and systemd strips quotes,
// so A={"b":1} would reach the container as A={b:1}.
func QuoteEnv(v string) string {
	if !strings.ContainsAny(v, " \t\"'\\") {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

// lines builds Lines, skipping empty values.
type lines []Line

func (l *lines) add(key string, values ...string) {
	for _, v := range values {
		if v != "" {
			*l = append(*l, Line{key, v})
		}
	}
}

// quoteWord quotes v for a quadlet key that splits its value into words, such
// as Sysctl=, when v holds whitespace: net.ipv4.ping_group_range=0 0 would
// otherwise be two. A value already in double quotes is left as it is.
func quoteWord(v string) string {
	if !strings.ContainsAny(v, " \t") || (len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`)) {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}
