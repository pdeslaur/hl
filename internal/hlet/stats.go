// Package hlet is the agent the lab's dashboard reads each host through: it
// serves the host's snapshot, which hl-snapshot.service writes, and an hour
// of live samples of its services' cgroups and of the host, read from files
// any user may read.
package hlet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/internal/wire"
)

// Stats is what hlet serves at /stats: the samples it keeps, oldest first.
type Stats struct {
	// Oldest is the time of the oldest host sample kept: the samples before
	// it, which a client polling with since may still hold, are gone.
	Oldest   time.Time               `json:"oldest,omitzero"`
	Host     []HostSample            `json:"host"`
	Services map[string]ServiceStats `json:"services"`
}

// ServiceStats is a service's samples: its user manager's cgroup, which
// holds all its processes, and each container's, by name.
type ServiceStats struct {
	Total      []CgroupSample            `json:"total"`
	Containers map[string][]CgroupSample `json:"containers,omitempty"`
}

// CgroupSample is a cgroup's counters at a time. CPU, throttling, OOM kills
// and pressure totals only grow: the dashboard takes rates between samples.
type CgroupSample struct {
	Time time.Time `json:"time"`
	// CPUUsec is cpu.stat's usage_usec; Throttled its nr_throttled.
	CPUUsec   uint64 `json:"cpuUsec"`
	Throttled uint64 `json:"throttled"`
	// Memory is what the kernel can't free by dropping caches: memory.stat's
	// anon, shmem (tmpfs, which only swap frees) and kernel less
	// slab_reclaimable, or memory.current without memory.stat. Cache is the
	// caches it can drop: file less shmem, and slab_reclaimable, such as
	// dentries and inodes. MemoryMax is memory.max, 0 without a limit.
	Memory    uint64 `json:"memory"`
	Cache     uint64 `json:"cache,omitempty"`
	MemoryMax uint64 `json:"memoryMax,omitempty"`
	// OOMKills is memory.events' oom_kill, which a restart otherwise hides.
	OOMKills uint64 `json:"oomKills"`
	// Pressure is time stalled, from cpu.pressure, memory.pressure and
	// io.pressure.
	CPUPressure    Pressure `json:"cpuPressure"`
	MemoryPressure Pressure `json:"memoryPressure"`
	IOPressure     Pressure `json:"ioPressure"`
	// Pids is pids.current.
	Pids uint64 `json:"pids"`
}

// Pressure is a pressure file's "some" line: the share of the last 10
// seconds some task stalled, and the total time stalled, in microseconds.
type Pressure struct {
	Avg10 float64 `json:"avg10"`
	Total uint64  `json:"total"`
}

// HostSample is the host's own state at a time.
type HostSample struct {
	Time time.Time `json:"time"`
	// Uptime is seconds since boot; Load the 1, 5 and 15 minute load.
	Uptime float64    `json:"uptime"`
	Load   [3]float64 `json:"load"`
	// MemTotal and MemAvailable are /proc/meminfo's, in bytes.
	MemTotal     uint64 `json:"memTotal"`
	MemAvailable uint64 `json:"memAvailable"`
	// Temperature is the first thermal zone's, in millidegrees Celsius: the
	// SoC's on a Raspberry Pi.
	Temperature int64 `json:"temperature,omitempty"`
	// The link's counters: bytes received and sent, and carrier changes.
	RxBytes        uint64 `json:"rxBytes"`
	TxBytes        uint64 `json:"txBytes"`
	CarrierChanges uint64 `json:"carrierChanges"`
	// DiskTotal and DiskFree are the root filesystem's, in bytes.
	DiskTotal uint64 `json:"diskTotal"`
	DiskFree  uint64 `json:"diskFree"`
	// VarTotal and VarFree are /var's, in bytes: 0 when it's on the root's disk.
	VarTotal uint64 `json:"varTotal,omitempty"`
	VarFree  uint64 `json:"varFree,omitempty"`
	// RebootNeeded is MicroOS's /run/reboot-needed: a transactional update
	// waits for a reboot.
	RebootNeeded bool `json:"rebootNeeded,omitempty"`
}

// Sampler samples the host and the services its snapshot lists, keeping
// the last Keep samples of each.
type Sampler struct {
	// Root prefixes every path it reads: "/" on a host.
	Root string
	// Snapshot is the snapshot's path, which lists the services and their
	// containers' cgroups.
	Snapshot string
	// Link is the host's network interface, such as eth0.
	Link string
	Keep int
	// LookupUID returns the uid of a service's user, whose user manager's
	// cgroup holds the service.
	LookupUID func(name string) (int, error)

	mu       sync.Mutex
	host     []HostSample
	services map[string]ServiceStats
}

// diskLogInterval is how often Run logs disk usage, for alerts on the logs.
const diskLogInterval = time.Minute

// Run samples every interval until ctx is done.
func (s *Sampler) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	var logged time.Time
	for {
		if err := s.Sample(time.Now()); err != nil {
			clog.FromContext(ctx).Warn("sampling", "error", err)
		}
		if h := s.latest(); h.Time.Sub(logged) >= diskLogInterval {
			logDisk(ctx, "/", h.DiskTotal, h.DiskFree)
			logDisk(ctx, "/var", h.VarTotal, h.VarFree)
			logged = h.Time
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// latest returns the host's last sample, or a zero one without any.
func (s *Sampler) latest() HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.host) == 0 {
		return HostSample{}
	}
	return s.host[len(s.host)-1]
}

func logDisk(ctx context.Context, mount string, total, free uint64) {
	if total == 0 {
		return
	}
	clog.FromContext(ctx).Info("disk usage", "mount", mount, "usedPercent", (total-free)*100/total, "free", free)
}

// Sample takes a sample of the host and of every service and container
// the snapshot lists, forgetting those it no longer does. Without a
// snapshot, it samples the host alone.
func (s *Sampler) Sample(now time.Time) error {
	host, err := s.sampleHost(now)
	if err != nil {
		return err
	}
	var snap wire.Snapshot
	b, err := os.ReadFile(s.path(s.Snapshot))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &snap); err != nil {
			return fmt.Errorf("%s: %w", s.Snapshot, err)
		}
	}

	services := map[string]ServiceStats{}
	var errs []error
	for name, svc := range snap.Services {
		// Without a user of its own, a service has no cgroup to sample.
		if svc.User == "" {
			continue
		}
		uid, err := s.LookupUID(svc.User)
		if err != nil {
			errs = append(errs, fmt.Errorf("service %s: %w", name, err))
			continue
		}
		dir := fmt.Sprintf("user.slice/user-%d.slice/user@%d.service", uid, uid)
		st := ServiceStats{Total: []CgroupSample{s.sampleCgroup(now, dir)}}
		for _, c := range svc.Containers {
			if c.CgroupPath == "" || c.State != "running" {
				continue
			}
			dir, err := containerCgroup(uid, c.CgroupPath)
			if err != nil {
				errs = append(errs, fmt.Errorf("service %s: container %.100q: %w", name, c.Name, err))
				continue
			}
			if st.Containers == nil {
				st.Containers = map[string][]CgroupSample{}
			}
			st.Containers[c.Name] = []CgroupSample{s.sampleCgroup(now, dir)}
		}
		services[name] = st
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.host = keep(append(s.host, host), s.Keep)
	old := s.services
	for name, st := range services {
		prev := old[name]
		st.Total = keep(append(prev.Total, st.Total...), s.Keep)
		for c, samples := range st.Containers {
			st.Containers[c] = keep(append(prev.Containers[c], samples...), s.Keep)
		}
		services[name] = st
	}
	s.services = services
	return errors.Join(errs...)
}

// Stats returns a copy of the samples kept taken after since, leaving out
// the series without any: the zero time returns them all.
func (s *Sampler) Stats(since time.Time) Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stats{Host: after(s.host, since, hostTime), Services: map[string]ServiceStats{}}
	if len(s.host) > 0 {
		st.Oldest = s.host[0].Time
	}
	for name, svc := range s.services {
		if cp, ok := svc.after(since); ok {
			st.Services[name] = cp
		}
	}
	return st
}

// Save writes the samples kept to path, for Load to read back after a
// restart.
func (s *Sampler) Save(path string) error {
	b, err := json.Marshal(s.Stats(time.Time{}))
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads back what Save wrote to path, keeping the samples taken after
// since, before the sampler runs. Without a file, it keeps nothing.
func (s *Sampler) Load(path string, since time.Time) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st Stats
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.host = keep(after(st.Host, since, hostTime), s.Keep)
	s.services = map[string]ServiceStats{}
	for name, svc := range st.Services {
		if cp, ok := svc.after(since); ok {
			cp.Total = keep(cp.Total, s.Keep)
			for c, samples := range cp.Containers {
				cp.Containers[c] = keep(samples, s.Keep)
			}
			s.services[name] = cp
		}
	}
	return nil
}

// after returns a copy of the samples taken after since, and whether there
// are any.
func (svc ServiceStats) after(since time.Time) (ServiceStats, bool) {
	cp := ServiceStats{Total: after(svc.Total, since, cgroupTime)}
	for c, samples := range svc.Containers {
		kept := after(samples, since, cgroupTime)
		if len(kept) == 0 {
			continue
		}
		if cp.Containers == nil {
			cp.Containers = map[string][]CgroupSample{}
		}
		cp.Containers[c] = kept
	}
	return cp, len(cp.Total) > 0
}

// Merge returns st with delta, what /stats?since= served after st's newest
// host sample, applied: its samples appended, the series it no longer has
// forgotten, and the samples before its Oldest dropped. That leaves st as
// /stats without since would have served it. A delta without Oldest, from
// an hlet that ignores since, is the whole of it, which replaces st.
func (st Stats) Merge(delta Stats) Stats {
	if delta.Oldest.IsZero() {
		return delta
	}
	out := Stats{
		Oldest:   delta.Oldest,
		Host:     merge(st.Host, delta.Host, delta.Oldest, hostTime),
		Services: map[string]ServiceStats{},
	}
	// Every sample takes each service's: one taken since, or none at all,
	// tells which the hlet still keeps.
	services := delta.Services
	if len(delta.Host) == 0 {
		services = st.Services
	}
	for name := range services {
		old, d := st.Services[name], delta.Services[name]
		svc := ServiceStats{Total: merge(old.Total, d.Total, delta.Oldest, cgroupTime)}
		containers := d.Containers
		if len(delta.Host) == 0 {
			containers = old.Containers
		}
		for c := range containers {
			if svc.Containers == nil {
				svc.Containers = map[string][]CgroupSample{}
			}
			svc.Containers[c] = merge(old.Containers[c], d.Containers[c], delta.Oldest, cgroupTime)
		}
		out.Services[name] = svc
	}
	return out
}

// after returns a copy of the samples taken after since.
func after[T any](samples []T, since time.Time, at func(T) time.Time) []T {
	var out []T
	for _, x := range samples {
		if at(x).After(since) {
			out = append(out, x)
		}
	}
	return out
}

// merge returns a copy of old's samples taken from oldest on, followed by
// delta's taken after them, so applying a delta twice changes nothing.
func merge[T any](old, delta []T, oldest time.Time, at func(T) time.Time) []T {
	out := after(old, oldest.Add(-1), at)
	var newest time.Time
	if len(out) > 0 {
		newest = at(out[len(out)-1])
	}
	return append(out, after(delta, newest, at)...)
}

func hostTime(h HostSample) time.Time     { return h.Time }
func cgroupTime(c CgroupSample) time.Time { return c.Time }

// keep returns the last n of samples.
func keep[T any](samples []T, n int) []T {
	if len(samples) > n {
		return append([]T(nil), samples[len(samples)-n:]...)
	}
	return samples
}

// containerCgroup returns a container's cgroup, relative to /sys/fs/cgroup,
// from the path its service's podman reported. The service's user can forge
// that path, so it must be in the slice of that user, uid.
func containerCgroup(uid int, reported string) (string, error) {
	dir := path.Clean("/" + reported)
	// The trailing slash keeps uid 2000 out of user-20001.slice.
	if slice := fmt.Sprintf("/user.slice/user-%d.slice/", uid); !strings.HasPrefix(dir, slice) {
		return "", fmt.Errorf("cgroup %.200q is outside %s", reported, slice)
	}
	return dir[1:], nil
}

// sampleCgroup reads the cgroup at dir, relative to /sys/fs/cgroup. A file
// a cgroup doesn't have, such as memory.max without a limit, reads 0.
func (s *Sampler) sampleCgroup(now time.Time, dir string) CgroupSample {
	root, err := os.OpenRoot(s.path("/sys/fs/cgroup"))
	if err != nil {
		return CgroupSample{Time: now}
	}
	defer root.Close()
	file := func(name string) string { return cgroupText(root, path.Join(dir, name)) }
	cpu := keyed(file("cpu.stat"))
	mem, cache := number(file("memory.current")), uint64(0)
	if stat := keyed(file("memory.stat")); len(stat) > 0 {
		kernel := stat["kernel"] - min(stat["slab_reclaimable"], stat["kernel"])
		mem = stat["anon"] + kernel + stat["shmem"]
		cache = stat["file"] - min(stat["shmem"], stat["file"]) + stat["kernel"] - kernel
	}
	return CgroupSample{
		Time:           now,
		CPUUsec:        cpu["usage_usec"],
		Throttled:      cpu["nr_throttled"],
		Memory:         mem,
		Cache:          cache,
		MemoryMax:      number(file("memory.max")),
		OOMKills:       keyed(file("memory.events"))["oom_kill"],
		CPUPressure:    pressure(file("cpu.pressure")),
		MemoryPressure: pressure(file("memory.pressure")),
		IOPressure:     pressure(file("io.pressure")),
		Pids:           number(file("pids.current")),
	}
}

func (s *Sampler) sampleHost(now time.Time) (HostSample, error) {
	h := HostSample{Time: now}
	if f := strings.Fields(text(s.path("/proc/uptime"))); len(f) > 0 {
		h.Uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	if f := strings.Fields(text(s.path("/proc/loadavg"))); len(f) >= 3 {
		for i := range h.Load {
			h.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	mem := keyed(text(s.path("/proc/meminfo")))
	h.MemTotal = mem["MemTotal:"] * 1024
	h.MemAvailable = mem["MemAvailable:"] * 1024
	// A machine whose first zone is no sensor, as on some PCs' ACPI, reads
	// a temperature near absolute zero: kept only above 0°C.
	if t, err := strconv.ParseInt(text(s.path("/sys/class/thermal/thermal_zone0/temp")), 10, 64); err == nil && t > 0 {
		h.Temperature = t
	}
	stats := filepath.Join("/sys/class/net", s.Link, "statistics")
	h.RxBytes = number(text(s.path(filepath.Join(stats, "rx_bytes"))))
	h.TxBytes = number(text(s.path(filepath.Join(stats, "tx_bytes"))))
	h.CarrierChanges = number(text(s.path(filepath.Join("/sys/class/net", s.Link, "carrier_changes"))))
	total, free, err := diskSpace(s.path("/"))
	if err != nil {
		return h, fmt.Errorf("statfs /: %w", err)
	}
	h.DiskTotal, h.DiskFree = total, free
	if s.varHasDisk() {
		h.VarTotal, h.VarFree, err = diskSpace(s.path("/var"))
		if err != nil {
			return h, fmt.Errorf("statfs /var: %w", err)
		}
	}
	_, err = os.Stat(s.path("/run/reboot-needed"))
	h.RebootNeeded = err == nil
	return h, nil
}

// varHasDisk reports whether /var is mounted from another device than /. It
// compares the mounts' sources, because a btrfs subvolume has a device number
// and filesystem ID of its own.
func (s *Sampler) varHasDisk() bool {
	sources := map[string]string{}
	for line := range strings.Lines(text(s.path("/proc/self/mountinfo"))) {
		mount, fs, ok := strings.Cut(line, " - ")
		m, f := strings.Fields(mount), strings.Fields(fs)
		if ok && len(m) > 4 && len(f) > 1 {
			sources[m[4]] = f[1]
		}
	}
	return sources["/var"] != "" && sources["/var"] != sources["/"]
}

func (s *Sampler) path(p string) string { return filepath.Join(s.Root, p) }

// maxCgroupFile is the largest cgroup file read, in bytes: they're a few KiB
// at most.
const maxCgroupFile = 64 << 10

// cgroupText returns the trimmed contents of the file name in root, or "" if
// it can't be read. It doesn't block on a FIFO, and refuses to leave root,
// anything but a regular file and a file over maxCgroupFile.
func cgroupText(root *os.Root, name string) string {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	// The kernel reports a cgroup file's size as 0: only reading tells.
	b, err := io.ReadAll(io.LimitReader(f, maxCgroupFile+1))
	if err != nil || len(b) > maxCgroupFile {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// text returns a file's contents, trimmed, or "" if it can't be read.
func text(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// number parses a file holding a number, or 0: "max", for no limit, too.
func number(text string) uint64 {
	n, _ := strconv.ParseUint(text, 10, 64)
	return n
}

// keyed parses a file of "<key> <number>" lines, such as cpu.stat or
// /proc/meminfo, whose keys end in a colon.
func keyed(text string) map[string]uint64 {
	out := map[string]uint64{}
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if n, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			out[fields[0]] = n
		}
	}
	return out
}

// pressure parses a pressure file's "some" line:
// some avg10=0.18 avg60=0.03 avg300=0.00 total=13435006
func pressure(text string) Pressure {
	var p Pressure
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		for _, f := range fields[1:] {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "avg10":
				p.Avg10, _ = strconv.ParseFloat(v, 64)
			case "total":
				p.Total, _ = strconv.ParseUint(v, 10, 64)
			}
		}
	}
	return p
}

// LookupUID returns the uid of the user named name, from the system's user
// database.
func LookupUID(name string) (int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(u.Uid)
}
