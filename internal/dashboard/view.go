package dashboard

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/pdeslaur/hl/internal/hlet"
	"github.com/pdeslaur/hl/internal/wire"
)

// State is a service's state, as its card shows it.
type State string

const (
	// Running: its pod and containers are up, its checks healthy.
	Running State = "running"
	// Degraded: up, but a container down or unhealthy, or a unit failed.
	Degraded State = "degraded"
	// Stopped: its pod isn't running.
	Stopped State = "stopped"
	// NotApplied: its host reports no such service.
	NotApplied State = "not applied"
	// Unknown: its host's hlet couldn't be reached.
	Unknown State = "unknown"
)

// HostView is a host's section: its own state and its services' cards.
type HostView struct {
	Name     string
	ReadOnly bool
	Err      string
	// Latest is the host's last sample; nil without one.
	Latest   *hlet.HostSample
	Taken    time.Time
	Services []ServiceView
}

// ServiceView is a service's card, and its page.
type ServiceView struct {
	Name     string
	Host     string
	State    State
	Problems []string
	Domains  []string
	Since    time.Time
	// CPU is the share of one core it used between its last two samples, in
	// percent; Memory its memory now. CPUSeries and MemorySeries are its last
	// hour of them, oldest first.
	CPU          float64
	Memory       uint64
	OOMKills     uint64
	CPUSeries    []float64
	MemorySeries []float64
	Containers   []ContainerView
	Units        []wire.UnitSnapshot
	Calls        []string
	Callers      []string
	Actions      []string
	Backup       string
}

// ContainerView is a row of a service's containers.
type ContainerView struct {
	Name      string
	Image     string
	Version   string
	Digest    string
	State     string
	Health    string
	Restarts  int
	OOMKilled bool
	Sidecar   bool
	// Oneshot runs once: quadlet removes it once it exits, so it's found
	// only while it runs, and its unit says how it ended.
	Oneshot bool
	// Expected is in the spec; Found on the host.
	Expected bool
	Found    bool
}

// hosts builds every host's section from the spec and the hosts' reports.
func hosts(spec *Spec, reps map[string]Report) []HostView {
	var out []HostView
	for _, name := range spec.HletHosts() {
		rep := reps[name]
		hv := HostView{Name: name, ReadOnly: spec.Hosts[name].ReadOnly}
		if rep.Err != nil {
			hv.Err = rep.Err.Error()
		}
		if rep.Snapshot != nil {
			hv.Taken = rep.Snapshot.Taken
		}
		if rep.Stats != nil && len(rep.Stats.Host) > 0 {
			hv.Latest = &rep.Stats.Host[len(rep.Stats.Host)-1]
		}
		for _, svc := range spec.ServicesOn(name) {
			hv.Services = append(hv.Services, service(spec, svc, rep))
		}
		out = append(out, hv)
	}
	return out
}

// service builds a service's card from the spec and its host's report.
func service(spec *Spec, name string, rep Report) ServiceView {
	ss := spec.Services[name]
	v := ServiceView{Name: name, Host: ss.Host, Domains: ss.Domains, Actions: ss.Actions}
	if ss.MTLS != nil {
		v.Calls, v.Callers = ss.MTLS.Calls, ss.MTLS.Callers
	}
	switch {
	case ss.Backup == nil:
		v.Backup = "none"
	case ss.Backup.Offsite:
		v.Backup = "local and offsite"
	default:
		v.Backup = "local"
	}
	if rep.Err != nil || rep.Snapshot == nil {
		v.State = Unknown
		return v
	}
	snap, ok := rep.Snapshot.Services[name]
	if !ok {
		v.State = NotApplied
		return v
	}
	v.Units = snap.Units
	v.Problems = append(v.Problems, snap.Errors...)

	found := map[string]wire.ContainerSnapshot{}
	for _, c := range snap.Containers {
		found[c.Name] = c
	}
	names := map[string]bool{}
	for n := range ss.Containers {
		names[n] = true
	}
	for n := range found {
		// The pod's infra container runs nothing.
		if n != name+"-infra" {
			names[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		sc, expected := ss.Containers[n]
		fc, ok := found[n]
		cv := ContainerView{Name: n, Image: sc.Image, Sidecar: sc.Sidecar, Oneshot: sc.Oneshot, Expected: expected, Found: ok}
		if !ok && sc.Oneshot {
			// Removed once it exited: its unit, quadlet's, says how.
			for _, u := range snap.Units {
				if u.Name == n+".service" {
					cv.State = u.Sub
				}
			}
		}
		if ok {
			cv.Image = fc.Image
			cv.Version = fc.Labels["org.opencontainers.image.version"]
			cv.Digest = fc.Digest
			cv.State = fc.State
			cv.Restarts = fc.Restarts
			cv.OOMKilled = fc.OOMKilled
			if fc.Health != nil {
				cv.Health = fc.Health.Status
			}
		}
		switch {
		case !expected:
			v.Problems = append(v.Problems, fmt.Sprintf("%s runs but isn't in the spec", n))
		case !ok && sc.Oneshot:
			// A failed run fails its unit, a problem of its own below.
		case !ok:
			v.Problems = append(v.Problems, fmt.Sprintf("%s isn't on the host", n))
		case sc.Oneshot && !oneshotOK(fc):
			v.Problems = append(v.Problems, fmt.Sprintf("%s exited with %d", n, fc.ExitCode))
		case !sc.Oneshot && fc.State != "running":
			v.Problems = append(v.Problems, fmt.Sprintf("%s is %s", n, fc.State))
		case cv.Health != "" && cv.Health != "healthy" && cv.Health != "starting":
			v.Problems = append(v.Problems, fmt.Sprintf("%s is %s", n, cv.Health))
		}
		v.Containers = append(v.Containers, cv)
	}

	pod := name + "-pod.service"
	podActive := false
	for _, u := range snap.Units {
		if u.Name == pod {
			podActive = u.Active == "active"
			v.Since = u.Since
		}
		if u.Active == "failed" {
			v.Problems = append(v.Problems, fmt.Sprintf("%s failed (%s)", u.Name, u.Result))
		}
	}
	switch {
	case !podActive:
		v.State = Stopped
	case len(v.Problems) > 0:
		v.State = Degraded
	default:
		v.State = Running
	}

	if rep.Stats != nil {
		if st, ok := rep.Stats.Services[name]; ok {
			v.CPUSeries = cpuSeries(st.Total)
			for _, s := range st.Total {
				v.MemorySeries = append(v.MemorySeries, float64(s.Memory))
			}
			if n := len(st.Total); n > 0 {
				v.Memory = st.Total[n-1].Memory
				v.OOMKills = st.Total[n-1].OOMKills
			}
			if n := len(v.CPUSeries); n > 0 {
				v.CPU = v.CPUSeries[n-1]
			}
		}
	}
	return v
}

// cpuSeries returns the share of one core used between each two samples,
// in percent.
func cpuSeries(samples []hlet.CgroupSample) []float64 {
	var out []float64
	for i := 1; i < len(samples); i++ {
		dt := samples[i].Time.Sub(samples[i-1].Time).Microseconds()
		if dt <= 0 || samples[i].CPUUsec < samples[i-1].CPUUsec {
			continue
		}
		out = append(out, float64(samples[i].CPUUsec-samples[i-1].CPUUsec)/float64(dt)*100)
	}
	return out
}

// bytes formats n bytes as a size people read.
func bytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ago formats how long ago t was, coarsely.
func ago(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// shortDigest returns the first 12 hex digits of a digest.
func shortDigest(d string) string {
	_, hex, _ := strings.Cut(d, ":")
	if len(hex) > 12 {
		return hex[:12]
	}
	return hex
}

// oneshotOK reports whether a one-shot container is running, or exited
// successfully, as it should once done.
func oneshotOK(c wire.ContainerSnapshot) bool {
	return c.State == "running" || (c.State == "exited" && c.ExitCode == 0)
}
