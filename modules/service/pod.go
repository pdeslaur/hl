package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

// Health mirrors #Container.health.
type Health = pod.Health

// Ordered is modules.Ordered: an object decoded in its key order.
type Ordered = modules.Ordered

// Entry is one key and value of an Ordered.
type Entry = modules.Entry

// Container mirrors #Container.
type Container struct {
	Image      string `json:"image"`
	Entrypoint string `json:"entrypoint,omitempty"`
	Exec       string `json:"exec,omitempty"`
	User       string `json:"user"`
	Group      string `json:"group"`
	Caps       struct {
		Drop []string `json:"drop"`
		Add  []string `json:"add"`
	} `json:"caps"`
	NoNewPrivileges bool                         `json:"noNewPrivileges"`
	AutoUpdate      string                       `json:"autoUpdate"`
	Env             Ordered                      `json:"env"`
	Mounts          []string                     `json:"mounts"`
	Devices         []string                     `json:"devices"`
	Secrets         []string                     `json:"secrets"`
	Sysctls         []string                     `json:"sysctls"`
	Health          *Health                      `json:"health,omitempty"`
	Notify          string                       `json:"notify,omitempty"`
	Oneshot         bool                         `json:"oneshot"`
	Requires        []string                     `json:"requires"`
	BindsTo         []string                     `json:"bindsTo"`
	Upholds         []string                     `json:"upholds"`
	After           []string                     `json:"after"`
	ReloadSignal    string                       `json:"reloadSignal,omitempty"`
	Reloads         []string                     `json:"reloads"`
	WorkloadAPI     bool                         `json:"workloadAPI"`
	JWTSVID         *JWTSVID                     `json:"jwtSVID,omitempty"`
	StartTimeout    string                       `json:"startTimeout,omitempty"`
	StopTimeout     int                          `json:"stopTimeout,omitempty"`
	Relabel         bool                         `json:"relabel"`
	Volumes         Volumes                      `json:"volumes"`
	Quadlet         map[string]map[string]Values `json:"quadlet,omitempty"`
}

// Values is a quadlet key's value, or its values for a repeated key.
type Values []string

// UnmarshalJSON decodes a string as one value, or a list of them.
func (v *Values) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = Values{s}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(v))
}

// JWTSVID mirrors #Container.jwtSVID.
type JWTSVID struct {
	Audience string `json:"audience"`
	Path     string `json:"path"`
}

// buildPod adds the service's containers and volumes to pd, its sidecars and
// its facets', and the files they read.
func (s *Service) buildPod(r *renderer, pd *pod.Pod) error {
	if wi, ok := workloadidentity.Of(s.Facets); ok {
		if err := wi.Check(); err != nil {
			return fmt.Errorf("%s uses a SPIFFE ID, but %w", s.Name, err)
		}
	}
	p := r.p

	names := s.containerNames()
	volumes := s.namedVolumes()
	for _, v := range volumes {
		pd.Volume(v)
	}

	// Quadlet stops a pod once its last container exits, which stops the
	// containers' units rather than letting Restart= bring them back: a
	// service with a single container would stay down. PodmanArgs= follows
	// quadlet's own --exit-policy, so it wins on any podman, unlike the
	// ExitPolicy= key, which older quadlets reject.
	//
	// Without a network, the pod is on podman's default, publishing its
	// ports on the host's address.
	switch {
	case s.Net.Macvlan != nil:
		pd.Network = "ns:" + p.NetNS
		pd.Unit = []pod.Line{{Key: "Requires", Value: p.ReadyService}, {Key: "After", Value: p.ReadyService}}
	case s.Net.Host != nil:
		pd.Network = "host"
	}
	pd.Keys = append(pd.Keys, pod.Line{Key: "PodmanArgs", Value: "--exit-policy=continue"})
	for _, ip := range s.DNS {
		pd.Keys = append(pd.Keys, pod.Line{Key: "DNS", Value: ip})
	}
	for _, port := range s.Ports {
		pd.Keys = append(pd.Keys, pod.Line{Key: "PublishPort", Value: fmt.Sprintf("%d:%d", port, port)})
	}

	// Each container's podman secrets and env files of derived secrets, and
	// the files the fetch unit writes for them all.
	podmanSecrets := map[string][]string{}
	envFiles := map[string][]string{}
	fetches := map[string]fetchFile{}
	for _, n := range names {
		c := s.Containers[n]
		if err := s.checkContainer(n, c); err != nil {
			return err
		}
		for _, line := range c.Secrets {
			name, _, _ := strings.Cut(line, ",")
			secret := s.Secrets[name]
			if !secret.derived() {
				podmanSecrets[n] = append(podmanSecrets[n], line)
				continue
			}
			f, err := derivedEnvFile(line)
			if err != nil {
				return fmt.Errorf("%s: container %s: %w", s.Name, n, err)
			}
			if f.Parts, err = secret.fetchParts(); err != nil {
				return fmt.Errorf("%s: secret %s: %w", s.Name, name, err)
			}
			fetches[f.Name] = f
			envFiles[n] = append(envFiles[n], s.secretsDir()+"/"+f.Name)
		}
	}
	if len(fetches) > 0 {
		if err := s.renderFetch(r, pd, fetches); err != nil {
			return err
		}
		fetch := s.Name + "-secrets.service"
		pd.Unit = append(pd.Unit, pod.Line{Key: "Requires", Value: fetch}, pod.Line{Key: "After", Value: fetch})
	}

	// What serves the Workload API, for the containers checkContainer lets
	// reach it.
	wi, _ := workloadidentity.Of(s.Facets)
	for _, n := range names {
		c := s.Containers[n]
		var vols []string
		for _, v := range c.Volumes {
			source, ro := strings.CutSuffix(v.Value, ":ro")
			var opts []string
			if ro {
				opts = append(opts, "ro")
			}
			if c.Relabel {
				opts = append(opts, "z")
			}
			line := s.volumeSource(p, source) + ":" + v.Key
			if len(opts) > 0 {
				line += ":" + strings.Join(opts, ",")
			}
			vols = append(vols, line)
		}
		var env []string
		for _, e := range c.Env {
			env = append(env, pod.QuoteEnv(e.Key+"="+e.Value))
		}
		if c.WorkloadAPI {
			api := wi.WorkloadAPI()
			vols = append(vols, api.Volume)
			env = append(env, api.Env())
		}
		// Written by ExecStartPre=, before podman creates the container, so
		// the mount's source exists, and fresh each start.
		svid := s.svidFile(n)
		if c.JWTSVID != nil {
			vols = append(vols, svid+":"+c.JWTSVID.Path+":ro")
		}
		spec := &pod.Container{
			Image:           c.Image,
			AddCapability:   c.Caps.Add,
			AddDevice:       c.Devices,
			AutoUpdate:      c.AutoUpdate,
			Name:            s.Name + "-" + n,
			DropCapability:  c.Caps.Drop,
			Entrypoint:      c.Entrypoint,
			Environment:     env,
			EnvironmentFile: envFiles[n],
			Exec:            c.Exec,
			Group:           c.Group,
			Health:          c.Health,
			Mount:           c.Mounts,
			NoNewPrivileges: c.NoNewPrivileges,
			Notify:          c.Notify,
			Oneshot:         c.Oneshot,
			Relabel:         c.Relabel,
			Quadlet:         c.quadlet(),
			Secret:          podmanSecrets[n],
			StopTimeout:     c.StopTimeout,
			Sysctl:          c.Sysctls,
			User:            c.User,
			Volume:          vols,
		}
		if c.JWTSVID != nil {
			spec.Service = append(spec.Service, pod.Line{Key: "ExecStartPre", Value: wi.JWTSVID(c.JWTSVID.Audience, svid)})
		}
		units := func(key string, containers []string) {
			for _, d := range containers {
				spec.Unit = append(spec.Unit, pod.Line{Key: key, Value: s.Name + "-" + d + ".service"})
			}
		}
		units("Requires", c.Requires)
		units("BindsTo", c.BindsTo)
		units("Upholds", c.Upholds)
		units("After", c.After)
		if c.ReloadSignal != "" {
			spec.Service = append(spec.Service, pod.Line{Key: "ExecReload", Value: "/usr/bin/podman kill --signal " + c.ReloadSignal + " " + spec.Name})
		}
		// Queued with --no-block: a container ordered after this one waits
		// for ExecStartPost=, which would wait for its reload. "-" ignores
		// the error for one that isn't running.
		for _, d := range c.Reloads {
			spec.Service = append(spec.Service, pod.Line{Key: "ExecStartPost", Value: "-/usr/bin/systemctl --user --no-block reload " + s.Name + "-" + d + ".service"})
		}
		if c.StartTimeout != "" {
			spec.Service = append(spec.Service, pod.Line{Key: "TimeoutStartSec", Value: c.StartTimeout})
		}
		pd.Add(spec)
	}

	svc := modules.Service{
		Name: s.Name, UID: s.UID, Host: r.h, Owner: r.owner, Home: p.Home, Config: p.Config, Pod: p.Pod,
		Facets:  s.Facets,
		Volumes: s.namedVolumes(),
	}
	if s.Net.Macvlan != nil {
		svc.Namespace = &modules.Namespace{Path: p.NetNS, Network: p.NetworkService, Bind: s.Name + "-netns-bind.service"}
	}
	// Facets' units run after the service's own; Render releases them.
	return r.b.Hold(func() error {
		for _, f := range s.Facets {
			if err := f.Extend(svc, pd, r.b); err != nil {
				return fmt.Errorf("%s: %w", s.Name, err)
			}
		}
		for _, f := range s.Facets {
			if fin, ok := f.(modules.Finisher); ok {
				if err := fin.Finish(svc, pd, r.b); err != nil {
					return fmt.Errorf("%s: %w", s.Name, err)
				}
			}
		}
		return nil
	})
}

// writePod writes the pod's quadlets. A container's file restarts its own
// unit, within the running pod; the pod's and the volumes' restart the pod.
func (s *Service) writePod(r *renderer, pd *pod.Pod, userMgr *bundle.Manager) error {
	p := r.p
	quadlets, err := pd.Render()
	if err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	for _, q := range quadlets {
		unit := p.Pod
		if q.Container != "" {
			unit = q.Container
			r.containers = append(r.containers, unit)
		}
		r.file(p.QuadletDir+"/"+q.File, r.owner, q.Text, unit, userMgr)
	}
	return nil
}

// named reports whether a volume source is a named volume of the service.
func named(source string) bool {
	return !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, "~/")
}

// volumeSource returns what a Volume= line mounts for source.
func (s *Service) volumeSource(p paths, source string) string {
	switch {
	case strings.HasPrefix(source, "~/"):
		return p.Home + source[1:]
	case named(source):
		return pod.VolumeUnit(s.Name, source)
	}
	return source
}

// checkContainer checks that a container's references name containers and
// secrets of the service.
func (s *Service) checkContainer(name string, c Container) error {
	for _, deps := range [][]string{c.Requires, c.BindsTo, c.Upholds, c.After, c.Reloads} {
		for _, d := range deps {
			if _, ok := s.Containers[d]; !ok || d == name {
				return fmt.Errorf("container %s depends on %q, which is not another container of %s", name, d, s.Name)
			}
		}
	}
	for _, d := range c.Reloads {
		if s.Containers[d].ReloadSignal == "" {
			return fmt.Errorf("container %s reloads %q, which sets no reloadSignal", name, d)
		}
	}
	// Podman's auto-update follows tags: a digest would pin it while it
	// seemed to update.
	if strings.Contains(c.Image, "@sha256:") && c.AutoUpdate != "off" {
		return fmt.Errorf("container %s pins its image by digest: set autoUpdate: \"off\"", name)
	}
	if c.WorkloadAPI && !s.spiffe() {
		return fmt.Errorf("container %s uses the Workload API, but %s sets no workloadidentity", name, s.Name)
	}
	if c.JWTSVID != nil && !s.spiffe() {
		return fmt.Errorf("container %s sets jwtSVID, but %s sets no workloadidentity", name, s.Name)
	}
	for _, line := range c.Secrets {
		secret, _, _ := strings.Cut(line, ",")
		if _, ok := s.Secrets[secret]; !ok {
			return fmt.Errorf("container %s uses secret %q, which is not in %s's secrets", name, secret, s.Name)
		}
	}
	return nil
}

func (s *Service) containerNames() []string {
	return slices.Sorted(maps.Keys(s.Containers))
}

// namedVolumes returns the service's named volumes, in the order the
// containers first mount them.
func (s *Service) namedVolumes() []string {
	var volumes []string
	seen := map[string]bool{}
	for _, n := range s.containerNames() {
		for _, v := range s.Containers[n].Volumes {
			source, _ := strings.CutSuffix(v.Value, ":ro")
			if named(source) && !seen[source] {
				seen[source] = true
				volumes = append(volumes, source)
			}
		}
	}
	return volumes
}

// quadlet returns the container's quadlet keys hl doesn't type, by
// section, each section's keys sorted.
func (c Container) quadlet() map[string][]pod.Line {
	if len(c.Quadlet) == 0 {
		return nil
	}
	out := map[string][]pod.Line{}
	for section, keys := range c.Quadlet {
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			for _, v := range keys[key] {
				out[section] = append(out[section], pod.Line{Key: key, Value: v})
			}
		}
	}
	return out
}
