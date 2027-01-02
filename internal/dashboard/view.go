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

// State is a service's state, as its row and page show it.
type State string

const (
	// Running: its pod and containers are up, its checks healthy.
	Running State = "running"
	// Degraded: up, but a container down or unhealthy, or a unit failed.
	Degraded State = "degraded"
	// Starting: up, but a container still starting, and nothing wrong.
	Starting State = "starting"
	// Stopped: its pod isn't running.
	Stopped State = "stopped"
	// NotApplied: its host reports no such service.
	NotApplied State = "not applied"
	// Unknown: its host's hlet couldn't be reached, or its snapshot is too old.
	Unknown State = "unknown"
)

// staleAfter is how old a host's snapshot can be before its states aren't
// trusted. Hosts take one every minute, so it leaves room for a few late or
// slow ones, and for the host's clock differing from the dashboard's.
const staleAfter = 5 * time.Minute

// stale reports whether a snapshot taken at taken is too old to trust.
func stale(now, taken time.Time) bool {
	return now.Sub(taken) > staleAfter
}

// PageData is the shared shell data for every page: the live fleet tree for
// the sidebar and active navigation marker.
type PageData struct {
	Title     string
	ActiveNav string
	// User is who is signed in, or "" when unknown.
	User string
	// LogoutPath is where User signs out.
	LogoutPath string
	// ViewOnly is why the user can't act on services, or "" when they can.
	ViewOnly string
	// PollInterval is how often the page refreshes itself, in milliseconds.
	PollInterval int
	Hosts        []HostView
	RunningCount int
	ServiceCount int
	LatestTaken  time.Time
	// Page-specific payload: one of Host or Service is set on detail views.
	Host    *HostView
	Service *ServiceView
	HostErr string
}

// HostView is a host's section: its own state and its services.
type HostView struct {
	Name     string
	Address  string
	ReadOnly bool
	Err      string
	// Latest is the host's last sample; nil without one.
	Latest *hlet.HostSample
	Taken  time.Time
	// Stale is whether its snapshot is too old to trust.
	Stale    bool
	Services []ServiceView
}

// MemUsed returns used memory in bytes, or 0 if unknown.
func (h HostView) MemUsed() uint64 {
	if h.Latest == nil || h.Latest.MemTotal < h.Latest.MemAvailable {
		return 0
	}
	return h.Latest.MemTotal - h.Latest.MemAvailable
}

// MemPercent returns memory usage as 0..100.
func (h HostView) MemPercent() float64 {
	if h.Latest == nil || h.Latest.MemTotal == 0 {
		return 0
	}
	return float64(h.MemUsed()) / float64(h.Latest.MemTotal) * 100
}

// DiskView is one of a host's disks.
type DiskView struct {
	// Mount is where it is mounted, or "" if it is the only one.
	Mount       string
	Total, Free uint64
}

// Used returns used disk space in bytes.
func (d DiskView) Used() uint64 {
	if d.Total < d.Free {
		return 0
	}
	return d.Total - d.Free
}

// Percent returns disk usage as 0..100.
func (d DiskView) Percent() float64 {
	if d.Total == 0 {
		return 0
	}
	return float64(d.Used()) / float64(d.Total) * 100
}

// Disks returns the host's disks: its root's, and /var's if it has its own.
func (h HostView) Disks() []DiskView {
	if h.Latest == nil || h.Latest.DiskTotal == 0 {
		return nil
	}
	root := DiskView{Total: h.Latest.DiskTotal, Free: h.Latest.DiskFree}
	if h.Latest.VarTotal == 0 {
		return []DiskView{root}
	}
	root.Mount = "/"
	return []DiskView{root, {Mount: "/var", Total: h.Latest.VarTotal, Free: h.Latest.VarFree}}
}

// Point is a single timestamped metric sample for time-series charts.
type Point struct {
	Time  time.Time
	Value float64
}

// ServiceView is a service's summary row and its detail page.
type ServiceView struct {
	Name     string
	Host     string
	ReadOnly bool
	Network  string
	State    State
	Problems []string
	Domains  []string
	Since    time.Time
	// CPU is the share of one core it used between its last two samples, in
	// percent; Memory its memory now, Cache the page cache it also holds,
	// and MemoryPeak the most Memory sampled. CPUSeries and MemorySeries are
	// its last hour of them, oldest first.
	CPU            float64
	Memory         uint64
	Cache          uint64
	MemoryPeak     uint64
	MemoryMax      uint64
	OOMKills       uint64
	CPUPressure    float64
	MemoryPressure float64
	IOPressure     float64
	Pids           uint64
	HasStats       bool
	CPUSeries      []float64
	MemorySeries   []float64
	CPUPoints      []Point
	MemoryPoints   []Point
	Containers     []ContainerView
	Units          []wire.UnitSnapshot
	Calls          []string
	Callers        []string
	Actions        []string
	Backup         string
	// ViewOnly is why the user can't act on it, or "" when they can.
	ViewOnly string
	// Action is the action running on it or on one of its containers, or that
	// last failed, if any.
	Action *ActionStatus
}

// RestartLabel is what the button restarting the service says.
func (v ServiceView) RestartLabel() string {
	if v.State == Stopped {
		return "Start"
	}
	return "Restart"
}

// Busy reports whether an action is running on the service, or on one of its
// containers.
func (v ServiceView) Busy() bool { return v.Action != nil && v.Action.Running() }

// BusyWith reports whether the running action is on container, or on the whole
// service if that's "".
func (v ServiceView) BusyWith(container string) bool {
	return v.Busy() && v.Action.Container == container
}

// CanRestart reports whether the spec allows restarting this service.
func (v ServiceView) CanRestart() bool {
	return !v.ReadOnly && slices.Contains(v.Actions, "restart")
}

// CanStop reports whether the spec allows stopping this service.
func (v ServiceView) CanStop() bool {
	return !v.ReadOnly && slices.Contains(v.Actions, "stop")
}

// CanRestartContainer reports whether c can be restarted alone: the spec has
// it, as long-running, and allows restarting the service, which isn't stopped.
func (v ServiceView) CanRestartContainer(c ContainerView) bool {
	return v.CanRestart() && v.State != Stopped && c.Expected && !c.Oneshot
}

// ContainerView is a row of a service's containers.
type ContainerView struct {
	Name         string
	Image        string
	Version      string
	Digest       string
	State        string
	Health       string
	Restarts     int
	OOMKilled    bool
	Sidecar      bool
	CPU          float64
	Memory       uint64
	CPUSeries    []float64
	MemorySeries []float64
	// Oneshot runs once: quadlet removes it once it exits, so it's found
	// only while it runs, and its unit says how it ended.
	Oneshot bool
	// Expected is in the spec; Found on the host.
	Expected bool
	Found    bool
	// Starting is whether it hasn't run yet, but its unit is starting it.
	Starting bool
}

// pageData builds the shared fleet shell (sidebar hosts and counts).
func pageData(spec *Spec, reps map[string]Report, now time.Time, title, activeNav string) PageData {
	hvs := hosts(spec, reps, now)
	pd := PageData{
		Title:     title,
		ActiveNav: activeNav,
		Hosts:     hvs,
	}
	for _, h := range hvs {
		if h.Taken.After(pd.LatestTaken) {
			pd.LatestTaken = h.Taken
		}
		for _, svc := range h.Services {
			pd.ServiceCount++
			if svc.State == Running {
				pd.RunningCount++
			}
		}
	}
	return pd
}

// hosts builds every host's section from the spec and the hosts' reports.
func hosts(spec *Spec, reps map[string]Report, now time.Time) []HostView {
	var out []HostView
	for _, name := range spec.HletHosts() {
		rep := reps[name]
		sh := spec.Hosts[name]
		hv := HostView{Name: name, Address: sh.Address, ReadOnly: sh.ReadOnly}
		if rep.Err != nil {
			hv.Err = rep.Err.Error()
		}
		if rep.Snapshot != nil {
			hv.Taken = rep.Snapshot.Taken
			hv.Stale = stale(now, hv.Taken)
		}
		if rep.Stats != nil && len(rep.Stats.Host) > 0 {
			hv.Latest = &rep.Stats.Host[len(rep.Stats.Host)-1]
		}
		for _, svc := range spec.ServicesOn(name) {
			hv.Services = append(hv.Services, service(spec, svc, rep, now))
		}
		out = append(out, hv)
	}
	return out
}

// service builds a service's view from the spec and its host's report.
func service(spec *Spec, name string, rep Report, now time.Time) ServiceView {
	ss := spec.Services[name]
	v := ServiceView{
		Name:     name,
		Host:     ss.Host,
		ReadOnly: spec.Hosts[ss.Host].ReadOnly,
		Network:  ss.Network,
		Domains:  ss.Domains,
		Actions:  ss.Actions,
	}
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
	if stale(now, rep.Snapshot.Taken) {
		v.State = Unknown
		v.Problems = []string{fmt.Sprintf("%s's last report is too old: %s", ss.Host, ago(now, rep.Snapshot.Taken))}
		return v
	}
	snap, ok := rep.Snapshot.Services[name]
	if !ok {
		v.State = NotApplied
		return v
	}
	v.Units = snap.Units
	v.Problems = append(v.Problems, snap.Errors...)

	var cStats map[string][]hlet.CgroupSample
	if rep.Stats != nil {
		if st, ok := rep.Stats.Services[name]; ok {
			cStats = st.Containers
			applyServiceStats(&v, st)
		}
	}

	containers, problems := buildContainers(name, ss, snap, cStats)
	v.Containers = containers
	v.Problems = append(v.Problems, problems...)

	podActive, since, problems := checkUnits(name, snap.Units)
	v.Since = since
	v.Problems = append(v.Problems, problems...)

	switch {
	case !podActive:
		v.State = Stopped
	case len(v.Problems) > 0:
		v.State = Degraded
	case slices.ContainsFunc(v.Containers, func(c ContainerView) bool { return c.Starting }):
		v.State = Starting
	default:
		v.State = Running
	}
	return v
}

// applyServiceStats sets a service's CPU, memory and pressure figures from
// its samples.
func applyServiceStats(v *ServiceView, st hlet.ServiceStats) {
	v.CPUPoints = cpuPoints(st.Total)
	v.MemoryPoints = memoryPoints(st.Total)
	v.CPUSeries = pointValues(v.CPUPoints)
	v.MemorySeries = pointValues(v.MemoryPoints)
	if n := len(st.Total); n > 0 {
		last := st.Total[n-1]
		v.HasStats = true
		v.Memory = last.Memory
		v.Cache = last.Cache
		for _, s := range st.Total {
			v.MemoryPeak = max(v.MemoryPeak, s.Memory)
		}
		v.MemoryMax = last.MemoryMax
		v.OOMKills = last.OOMKills
		v.CPUPressure = last.CPUPressure.Avg10
		v.MemoryPressure = last.MemoryPressure.Avg10
		v.IOPressure = last.IOPressure.Avg10
		v.Pids = last.Pids
	}
	if n := len(v.CPUSeries); n > 0 {
		v.CPU = v.CPUSeries[n-1]
	}
}

// buildContainers compares a service's containers with its spec. It returns a
// row for each, by name, and the problems found, in the same order. cStats
// holds each container's samples.
func buildContainers(name string, ss SpecService, snap wire.ServiceSnapshot, cStats map[string][]hlet.CgroupSample) ([]ContainerView, []string) {
	found := map[string]wire.ContainerSnapshot{}
	for _, c := range snap.Containers {
		found[c.Name] = c
	}
	units := map[string]wire.UnitSnapshot{}
	for _, u := range snap.Units {
		units[u.Name] = u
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
	var containers []ContainerView
	var problems []string
	for _, n := range slices.Sorted(maps.Keys(names)) {
		sc, expected := ss.Containers[n]
		fc, ok := found[n]
		cv := ContainerView{Name: n, Image: sc.Image, Sidecar: sc.Sidecar, Oneshot: sc.Oneshot, Expected: expected, Found: ok}
		unit := units[n+".service"] // Quadlet's.
		if !ok && sc.Oneshot {
			// Removed once it exited: its unit says how.
			cv.State = unit.Sub
		}
		// podman reports a container as created, then initialized, before it runs.
		cv.Starting = expected && unit.Starting() && (!ok || fc.State == "created" || fc.State == "initialized")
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
		if samples := cStats[n]; len(samples) > 0 {
			cv.CPUSeries = cpuSeries(samples)
			cv.MemorySeries = memorySeries(samples)
			cv.Memory = samples[len(samples)-1].Memory
			if len(cv.CPUSeries) > 0 {
				cv.CPU = cv.CPUSeries[len(cv.CPUSeries)-1]
			}
		}
		switch {
		case !expected:
			problems = append(problems, fmt.Sprintf("%s runs but isn't in the spec", n))
		case cv.Starting:
			// Not a problem yet: a start that fails is one.
		case !ok && sc.Oneshot:
			// A failed run fails its unit, a problem checkUnits reports.
		case !ok:
			problems = append(problems, fmt.Sprintf("%s isn't on the host", n))
		case sc.Oneshot && !oneshotOK(fc):
			problems = append(problems, fmt.Sprintf("%s exited with %d", n, fc.ExitCode))
		case !sc.Oneshot && fc.State != "running":
			problems = append(problems, fmt.Sprintf("%s is %s", n, fc.State))
		case cv.Health != "" && cv.Health != "healthy" && cv.Health != "starting":
			problems = append(problems, fmt.Sprintf("%s is %s", n, cv.Health))
		}
		containers = append(containers, cv)
	}
	return containers, problems
}

// checkUnits reports whether a service's pod is active and since when it has
// been in that state, and returns a problem for each failed unit.
func checkUnits(name string, units []wire.UnitSnapshot) (podActive bool, since time.Time, problems []string) {
	pod := name + "-pod.service"
	for _, u := range units {
		if u.Name == pod {
			podActive = u.Active == "active"
			since = u.Since
		}
		if u.Active == "failed" {
			problems = append(problems, fmt.Sprintf("%s failed (%s)", u.Name, u.Result))
		}
	}
	return podActive, since, problems
}

// cpuPoints returns timestamped CPU shares of one core used between each two
// samples, in percent.
func cpuPoints(samples []hlet.CgroupSample) []Point {
	var out []Point
	for i := 1; i < len(samples); i++ {
		dt := samples[i].Time.Sub(samples[i-1].Time).Microseconds()
		if dt <= 0 || samples[i].CPUUsec < samples[i-1].CPUUsec {
			continue
		}
		out = append(out, Point{
			Time:  samples[i].Time,
			Value: float64(samples[i].CPUUsec-samples[i-1].CPUUsec) / float64(dt) * 100,
		})
	}
	return out
}

func memoryPoints(samples []hlet.CgroupSample) []Point {
	out := make([]Point, 0, len(samples))
	for _, s := range samples {
		out = append(out, Point{Time: s.Time, Value: float64(s.Memory)})
	}
	return out
}

func pointValues(pts []Point) []float64 {
	out := make([]float64, 0, len(pts))
	for _, p := range pts {
		out = append(out, p.Value)
	}
	return out
}

// cpuSeries returns the share of one core used between each two samples,
// in percent.
func cpuSeries(samples []hlet.CgroupSample) []float64 {
	return pointValues(cpuPoints(samples))
}

func memorySeries(samples []hlet.CgroupSample) []float64 {
	return pointValues(memoryPoints(samples))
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

// formatUptime formats uptime seconds coarsely (e.g. "21d 4h", "3h 12m").
func formatUptime(secs float64) string {
	if secs <= 0 {
		return "—"
	}
	d := time.Duration(secs) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", max(1, mins))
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
