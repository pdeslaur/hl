package hlet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/internal/wire"
)

const appCgroup = "/user.slice/user-2000.slice/user@2000.service/app.slice/svc-app.service/libpod-payload-abc"

// fakeHost is a root holding the files a sampler reads: svc's user manager's
// cgroup, its running container's, and the host's own.
func fakeHost(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(p, data string) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cgroup := func(dir string, usage int, memoryMax string) {
		d := "/sys/fs/cgroup" + dir
		write(d+"/cpu.stat", fmt.Sprintf("usage_usec %d\nuser_usec 1\nnr_throttled 2\n", usage))
		write(d+"/memory.current", "1048576\n")
		write(d+"/memory.stat", "anon 524288\nfile 524288\ninactive_file 262144\n")
		write(d+"/memory.max", memoryMax+"\n")
		write(d+"/memory.events", "low 0\noom 1\noom_kill 1\n")
		write(d+"/cpu.pressure", "some avg10=1.25 avg60=0.50 avg300=0.10 total=2200\nfull avg10=0.75 avg60=0.20 avg300=0.05 total=1100\n")
		write(d+"/memory.pressure", "some avg10=0.18 avg60=0.03 avg300=0.00 total=13435006\nfull avg10=0.10 avg60=0.03 avg300=0.00 total=11336347\n")
		write(d+"/io.pressure", "some avg10=3.50 avg60=1.50 avg300=0.40 total=4400\nfull avg10=2.50 avg60=1.00 avg300=0.30 total=3300\n")
		write(d+"/pids.current", "7\n")
	}
	cgroup("/user.slice/user-2000.slice/user@2000.service", 5000, "max")
	cgroup(appCgroup, 3000, "2097152")
	write("/proc/uptime", "1234.5 4000.0\n")
	write("/proc/loadavg", "0.50 0.40 0.30 1/200 999\n")
	write("/proc/meminfo", "MemTotal:        8000000 kB\nMemFree:  1 kB\nMemAvailable:    6000000 kB\n")
	write("/sys/class/thermal/thermal_zone0/temp", "48312\n")
	write("/sys/class/net/eth0/statistics/rx_bytes", "100\n")
	write("/sys/class/net/eth0/statistics/tx_bytes", "200\n")
	write("/sys/class/net/eth0/carrier_changes", "3\n")
	write("/run/reboot-needed", "")
	return root
}

func writeSnapshot(t *testing.T, root string, snap wire.Snapshot) {
	t.Helper()
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "/run/hlet/snapshot.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func sampler(root string) *Sampler {
	return &Sampler{
		Root:     root,
		Snapshot: "/run/hlet/snapshot.json",
		Link:     "eth0",
		Keep:     2,
		LookupUID: func(name string) (int, error) {
			if name == "svc" {
				return 2000, nil
			}
			return 0, fmt.Errorf("no user %s", name)
		},
	}
}

func TestSample(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{
		"svc": {User: "svc", Containers: []wire.ContainerSnapshot{
			{Name: "svc-app", State: "running", CgroupPath: appCgroup},
			// Stopped: no cgroup to sample.
			{Name: "svc-migrate", State: "exited", CgroupPath: "/gone"},
		}},
	}})
	s := sampler(root)
	t0 := time.Unix(1000, 0).UTC()
	for i := range 3 {
		if err := s.Sample(t0.Add(time.Duration(i) * 5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	st := s.Stats(time.Time{})

	// Kept: the last 2 of 3.
	if len(st.Host) != 2 || !st.Host[0].Time.Equal(t0.Add(5*time.Second)) {
		t.Fatalf("host samples = %+v, want the last 2", st.Host)
	}
	h := st.Host[1]
	h.DiskTotal, h.DiskFree = 0, 0 // the test machine's
	want := HostSample{
		Time: t0.Add(10 * time.Second), Uptime: 1234.5, Load: [3]float64{0.5, 0.4, 0.3},
		MemTotal: 8000000 * 1024, MemAvailable: 6000000 * 1024, Temperature: 48312,
		RxBytes: 100, TxBytes: 200, CarrierChanges: 3, RebootNeeded: true,
	}
	if h != want {
		t.Errorf("host sample:\n got %+v\nwant %+v", h, want)
	}

	svc := st.Services["svc"]
	if len(svc.Total) != 2 {
		t.Fatalf("svc's samples = %d, want 2", len(svc.Total))
	}
	wantTotal := CgroupSample{
		Time: t0.Add(10 * time.Second), CPUUsec: 5000, Throttled: 2, Memory: 524288, Cache: 524288, OOMKills: 1,
		CPUPressure:    Pressure{Avg10: 1.25, Total: 2200},
		MemoryPressure: Pressure{Avg10: 0.18, Total: 13435006},
		IOPressure:     Pressure{Avg10: 3.5, Total: 4400},
		Pids:           7,
	}
	if svc.Total[1] != wantTotal {
		t.Errorf("svc's total:\n got %+v\nwant %+v", svc.Total[1], wantTotal)
	}
	if len(svc.Containers) != 1 || len(svc.Containers["svc-app"]) != 2 {
		t.Fatalf("svc's containers = %+v, want svc-app's 2 samples alone", svc.Containers)
	}
	// Unlike the total, the container has a memory limit.
	wantApp := wantTotal
	wantApp.CPUUsec, wantApp.MemoryMax = 3000, 2097152
	if got := svc.Containers["svc-app"][1]; got != wantApp {
		t.Errorf("svc-app's sample:\n got %+v\nwant %+v", got, wantApp)
	}
}

// Lines of mountinfo for a host whose /var has its own disk.
const (
	rootMount = "30 1 0:27 /@/.snapshots/21/snapshot / ro,relatime shared:1 - btrfs /dev/mapper/cr_root rw\n"
	varMount  = "50 30 0:45 / /var rw,relatime shared:2 - btrfs /dev/mapper/cr_var rw\n"
)

// writeMounts gives the fake host at root a /var directory and a mountinfo.
func writeMounts(t *testing.T, root, mounts string) {
	t.Helper()
	for _, d := range []string{"/proc/self", "/var"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "/proc/self/mountinfo"), []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSampleVarDisk(t *testing.T) {
	for _, tc := range []struct {
		name, mounts string
		want         bool
	}{
		{"own disk", rootMount + varMount, true},
		{"subvolume of the root's disk", rootMount + "50 30 0:45 /@/var /var rw,relatime shared:2 - btrfs /dev/mapper/cr_root rw\n", false},
		{"not a mount", rootMount, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeHost(t)
			writeMounts(t, dir, tc.mounts)
			h, err := sampler(dir).sampleHost(time.Unix(1000, 0))
			if err != nil {
				t.Fatal(err)
			}
			if got := h.VarTotal > 0; got != tc.want {
				t.Errorf("VarTotal = %d, want one: %t", h.VarTotal, tc.want)
			}
		})
	}
}

func TestRunLogsDisks(t *testing.T) {
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(clog.WithLogger(t.Context(), clog.New(slog.NewJSONHandler(&logs, nil))))
	cancel() // Run samples once, then returns.
	sampler(fakeHost(t)).Run(ctx, time.Hour)

	var got struct {
		Msg         string
		Mount       string
		UsedPercent *int
	}
	if err := json.Unmarshal(logs.Bytes(), &got); err != nil {
		t.Fatalf("logs = %q, want one line of JSON: %v", logs.String(), err)
	}
	if got.Msg != "disk usage" || got.Mount != "/" || got.UsedPercent == nil {
		t.Errorf("logs = %s, want the root disk's usage", logs.String())
	}
}

// Run samples on every tick, but logs each disk's usage once a minute.
func TestRunRepeats(t *testing.T) {
	root := fakeHost(t)
	writeMounts(t, root, rootMount+varMount)
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		ctx := clog.WithLogger(t.Context(), clog.New(slog.NewJSONHandler(&logs, nil)))
		ctx, cancel := context.WithTimeout(ctx, 61*time.Second)
		defer cancel()
		s := sampler(root)
		s.Keep = 100 // more than Run takes
		s.Run(ctx, 5*time.Second)

		// At 0, 5, ..., 60 seconds.
		if got := len(s.Stats(time.Time{}).Host); got != 13 {
			t.Errorf("host samples = %d, want 13", got)
		}
		// At 0 and 60 seconds.
		for _, mount := range []string{"/", "/var"} {
			line := fmt.Sprintf(`"msg":"disk usage","mount":%q,`, mount)
			if got := strings.Count(logs.String(), line); got != 2 {
				t.Errorf("%s's usage was logged %d times, want 2; logs:\n%s", mount, got, logs.String())
			}
		}
	})
}

func TestSampleForgetsServices(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}}})
	s := sampler(root)
	if err := s.Sample(time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{}})
	if err := s.Sample(time.Unix(1005, 0)); err != nil {
		t.Fatal(err)
	}
	if st := s.Stats(time.Time{}); len(st.Services) != 0 || len(st.Host) != 2 {
		t.Errorf("stats = %d services, %d host samples; want the host's alone", len(st.Services), len(st.Host))
	}
}

func TestSampleWithoutSnapshot(t *testing.T) {
	s := sampler(fakeHost(t))
	if err := s.Sample(time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if st := s.Stats(time.Time{}); len(st.Services) != 0 || len(st.Host) != 1 {
		t.Errorf("stats = %d services, %d host samples; want the host's alone", len(st.Services), len(st.Host))
	}
}

// A service whose user is gone is reported, and the others still sampled.
func TestSampleUnknownUser(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}, "gone": {User: "gone"}}})
	s := sampler(root)
	err := s.Sample(time.Unix(1000, 0))
	if err == nil || !strings.Contains(err.Error(), "service gone: no user gone") {
		t.Errorf("error = %v, want one naming gone", err)
	}
	if _, ok := s.Stats(time.Time{}).Services["svc"]; !ok {
		t.Error("svc wasn't sampled")
	}
}

// A container whose cgroup isn't in its service's user's slice is refused,
// and the rest of its service still sampled.
func TestSampleForeignCgroup(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"another user's slice", "/user.slice/user-3000.slice/user@3000.service/x"},
		{"a uid the service's is a prefix of", "/user.slice/user-20001.slice/user@20001.service/x"},
		{"from its own slice into another's", "/user.slice/user-2000.slice/../user-3000.slice/x"},
		{"the host's", "/system.slice/sshd.service"},
		{"the whole slice", "/user.slice/user-2000.slice"},
		{"out of the cgroups", "/../../../dev/shm/x"},
		{"relative", "../../../dev/shm/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := fakeHost(t)
			writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{
				"svc": {User: "svc", Containers: []wire.ContainerSnapshot{
					{Name: "forged", State: "running", CgroupPath: tc.path},
					{Name: "svc-app", State: "running", CgroupPath: appCgroup},
				}},
			}})
			s := sampler(root)
			err := s.Sample(time.Unix(1000, 0))
			if err == nil || !strings.Contains(err.Error(), `service svc: container "forged": cgroup`) {
				t.Errorf("error = %v, want one naming svc and its container", err)
			}
			st := s.Stats(time.Time{})
			svc := st.Services["svc"]
			if len(st.Host) != 1 || len(svc.Total) != 1 {
				t.Errorf("%d host, %d svc samples; want 1, 1", len(st.Host), len(svc.Total))
			}
			if len(svc.Containers) != 1 || len(svc.Containers["svc-app"]) != 1 {
				t.Errorf("svc's containers = %+v, want svc-app's sample alone", svc.Containers)
			}
		})
	}
}

// Whatever path it's given, cgroupText stays in its root and reads no more
// than maxCgroupFile.
func TestCgroupText(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cgroup"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"outside":        "1",
		"cgroup/largest": strings.Repeat("1", maxCgroupFile),
		"cgroup/larger":  strings.Repeat("1", maxCgroupFile+1),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(filepath.Join(dir, "cgroup"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, want := range map[string]int{
		"largest":    maxCgroupFile,
		"larger":     0,
		"../outside": 0,
		".":          0,
		"missing":    0,
	} {
		if got := len(cgroupText(root, name)); got != want {
			t.Errorf("cgroupText(%q) read %d bytes, want %d", name, got, want)
		}
	}
}

// A service without a user of its own, such as one that only places files
// for another service, isn't sampled and isn't an error.
func TestSampleServiceWithoutUser(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}, "files": {}}})
	s := sampler(root)
	if err := s.Sample(time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	st := s.Stats(time.Time{})
	if _, ok := st.Services["files"]; ok {
		t.Error("files was sampled")
	}
	if _, ok := st.Services["svc"]; !ok {
		t.Error("svc wasn't sampled")
	}
}

func TestHandler(t *testing.T) {
	root := fakeHost(t)
	s := sampler(root)
	srv := httptest.NewServer(Handler(filepath.Join(root, "/run/hlet/snapshot.json"), s, nil))
	defer srv.Close()
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(b)
	}

	if code, _ := get("/snapshot"); code != http.StatusServiceUnavailable {
		t.Errorf("GET /snapshot before one = %d, want 503", code)
	}
	writeSnapshot(t, root, wire.Snapshot{Taken: time.Unix(0, 0).UTC(), Services: map[string]wire.ServiceSnapshot{}})
	if code, body := get("/snapshot"); code != http.StatusOK || body != `{"taken":"1970-01-01T00:00:00Z","services":{}}` {
		t.Errorf("GET /snapshot = %d %s", code, body)
	}

	if err := s.Sample(time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	code, body := get("/stats")
	var st Stats
	if err := json.Unmarshal([]byte(body), &st); code != http.StatusOK || err != nil || len(st.Host) != 1 {
		t.Errorf("GET /stats = %d %s (%v)", code, body, err)
	}

	resp, err := http.Post(srv.URL+"/snapshot", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /snapshot = %d, want 405", resp.StatusCode)
	}
}

// A first thermal zone that's no sensor reads near absolute zero: no
// temperature at all.
func TestSampleWithoutSensor(t *testing.T) {
	root := fakeHost(t)
	if err := os.WriteFile(filepath.Join(root, "/sys/class/thermal/thermal_zone0/temp"), []byte("-269000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := sampler(root)
	if err := s.Sample(time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if got := s.Stats(time.Time{}).Host[0].Temperature; got != 0 {
		t.Errorf("temperature = %d, want none", got)
	}
}

func TestMemory(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}}})
	dir := filepath.Join(root, "/sys/fs/cgroup/user.slice/user-2000.slice/user@2000.service")
	s := sampler(root)
	sample := func(at int64) CgroupSample {
		t.Helper()
		if err := s.Sample(time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
		total := s.Stats(time.Time{}).Services["svc"].Total
		return total[len(total)-1]
	}

	// Anonymous, tmpfs and unreclaimable kernel memory count; tmpfs is file
	// pages, but not cache the kernel can drop, while reclaimable slab is.
	stat := "anon 1000\nkernel 200\nslab_reclaimable 150\nshmem 30\nfile 530\nactive_file 400\ninactive_file 100\n"
	if err := os.WriteFile(filepath.Join(dir, "memory.stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sample(1000); got.Memory != 1080 || got.Cache != 650 {
		t.Errorf("memory, cache = %d, %d; want 1080, 650", got.Memory, got.Cache)
	}

	// Without memory.stat: memory.current, cache unknown.
	if err := os.Remove(filepath.Join(dir, "memory.stat")); err != nil {
		t.Fatal(err)
	}
	if got := sample(1005); got.Memory != 1048576 || got.Cache != 0 {
		t.Errorf("without memory.stat: memory, cache = %d, %d; want 1048576, 0", got.Memory, got.Cache)
	}
}

// Samples saved on stopping are read back on starting, less those older
// than the window and beyond Keep; without a file, there are none.
func TestSaveLoad(t *testing.T) {
	root := fakeHost(t)
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{
		"svc": {User: "svc", Containers: []wire.ContainerSnapshot{{Name: "svc-app", State: "running", CgroupPath: appCgroup}}},
	}})
	path := filepath.Join(t.TempDir(), "samples.json")
	t0 := time.Unix(1000, 0).UTC()

	s := sampler(root)
	s.Keep = 3
	for i := range 3 {
		if err := s.Sample(t0.Add(time.Duration(i) * 5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}

	restarted := sampler(root)
	restarted.Keep = 3
	if err := restarted.Load(path, t0); err != nil {
		t.Fatal(err)
	}
	st := restarted.Stats(time.Time{})
	if len(st.Host) != 2 || !st.Oldest.Equal(t0.Add(5*time.Second)) {
		t.Errorf("loaded host samples = %d from %v, want 2 from %v", len(st.Host), st.Oldest, t0.Add(5*time.Second))
	}
	if svc := st.Services["svc"]; len(svc.Total) != 2 || len(svc.Containers["svc-app"]) != 2 {
		t.Errorf("loaded svc = %+v, want 2 samples of its total and its container", svc)
	}

	// Sampling on carries on from them.
	if err := restarted.Sample(t0.Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if st := restarted.Stats(time.Time{}); len(st.Host) != 3 || len(st.Services["svc"].Total) != 3 {
		t.Errorf("after a sample: %d host, %d svc samples; want 3, 3", len(st.Host), len(st.Services["svc"].Total))
	}

	fresh := sampler(root)
	if err := fresh.Load(filepath.Join(t.TempDir(), "none.json"), t0); err != nil {
		t.Errorf("Load without a file = %v", err)
	}
	if st := fresh.Stats(time.Time{}); len(st.Host) != 0 {
		t.Errorf("without a file: %d host samples, want none", len(st.Host))
	}
}
