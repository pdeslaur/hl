package dashboard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/hlet"
	"github.com/pdeslaur/hl/internal/wire"
)

var t0 = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

// testSpec has web on pi01, with an app, a migration and a proxy, and db,
// which pi01 doesn't report, and cache on pi02, whose hlet is down.
func testSpec() *Spec {
	return &Spec{
		Port: 9450,
		Hosts: map[string]SpecHost{
			"pi01":    {Address: "pi01.example.com"},
			"pi02":    {Address: "pi02.example.com", ReadOnly: true},
			"console": {Address: "console.example.com"},
		},
		Services: map[string]SpecService{
			"web": {Host: "pi01", Domains: []string{"web.example.com"}, Actions: []string{"restart"}, Backup: &SpecBackup{Offsite: true},
				Containers: map[string]SpecContainer{
					"web-app":     {Image: "x.io/app:1", Health: true},
					"web-migrate": {Image: "x.io/app:1", Oneshot: true},
					"web-proxy":   {Image: "x.io/caddy", Sidecar: true},
				}},
			"db":    {Host: "pi01", Containers: map[string]SpecContainer{"db-app": {Image: "x.io/db"}}},
			"cache": {Host: "pi02", Containers: map[string]SpecContainer{"cache-app": {Image: "x.io/cache"}}},
		},
	}
}

func running(name string) wire.ContainerSnapshot {
	return wire.ContainerSnapshot{Name: name, State: "running", Image: "x.io/" + name}
}

func webSnapshot(containers ...wire.ContainerSnapshot) wire.ServiceSnapshot {
	return wire.ServiceSnapshot{
		Units: []wire.UnitSnapshot{
			{Name: "web-pod.service", Active: "active", Sub: "running", Since: t0.Add(-2 * time.Hour)},
			{Name: "web-backup.timer", Active: "active", Sub: "waiting"},
		},
		Containers: containers,
	}
}

func healthyWeb() wire.ServiceSnapshot {
	app := running("web-app")
	app.Health = &wire.HealthSnapshot{Status: "healthy"}
	app.Labels = map[string]string{"org.opencontainers.image.version": "1.2.3"}
	migrate := wire.ContainerSnapshot{Name: "web-migrate", State: "exited"}
	return webSnapshot(app, migrate, running("web-proxy"), running("web-infra"))
}

func TestServiceState(t *testing.T) {
	spec := testSpec()
	unhealthy := healthyWeb()
	unhealthy.Containers[0].Health.Status = "unhealthy"
	failedMigration := healthyWeb()
	failedMigration.Containers[1].ExitCode = 1
	stopped := healthyWeb()
	stopped.Units[0].Active = "inactive"
	failedUnit := healthyWeb()
	failedUnit.Units[1].Active, failedUnit.Units[1].Result = "failed", "exit-code"
	extra := healthyWeb()
	extra.Containers = append(extra.Containers, running("web-debug"))
	missing := healthyWeb()
	missing.Containers = missing.Containers[1:]
	// Quadlet removes a one-shot container once it exits.
	migrated := healthyWeb()
	migrated.Containers = slices.DeleteFunc(migrated.Containers, func(c wire.ContainerSnapshot) bool { return c.Name == "web-migrate" })
	migrated.Units = append(migrated.Units, wire.UnitSnapshot{Name: "web-migrate.service", Active: "active", Sub: "exited"})
	leftover := healthyWeb()
	leftover.Units = append(leftover.Units, wire.UnitSnapshot{Name: "web-old.service", Active: "failed", Result: "exit-code", Undeclared: true})
	exited := healthyWeb()
	exited.Containers[0].State = "exited"
	unread := healthyWeb()
	unread.Errors = []string{"podman: timed out"}
	// The fleet and host pages show only the first problem.
	several := healthyWeb()
	several.Units[1].Active, several.Units[1].Result = "failed", "exit-code"
	several.Containers[0].State = "exited"
	several.Containers[1].ExitCode = 1
	slices.Reverse(several.Containers)
	several.Errors = []string{"systemd: timed out", "podman: timed out"}

	for _, tc := range []struct {
		name     string
		rep      Report
		want     State
		problems []string
	}{
		{"running", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": healthyWeb()}}}, Running, nil},
		{"unhealthy", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": unhealthy}}}, Degraded, []string{"web-app is unhealthy"}},
		{"failed migration", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": failedMigration}}}, Degraded, []string{"web-migrate exited with 1"}},
		{"failed unit", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": failedUnit}}}, Degraded, []string{"web-backup.timer failed (exit-code)"}},
		{"extra container", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": extra}}}, Degraded, []string{"web-debug runs but isn't in the spec"}},
		{"missing container", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": missing}}}, Degraded, []string{"web-app isn't on the host"}},
		{"one-shot removed", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": migrated}}}, Running, nil},
		{"undeclared failed unit", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": leftover}}}, Degraded, []string{"web-old.service failed (exit-code)"}},
		{"exited container", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": exited}}}, Degraded, []string{"web-app is exited"}},
		{"snapshot error", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": unread}}}, Degraded, []string{"podman: timed out"}},
		{"several problems", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": several}}}, Degraded, []string{
			"systemd: timed out", "podman: timed out", "web-app is exited", "web-migrate exited with 1", "web-backup.timer failed (exit-code)",
		}},
		{"stopped", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": stopped}}}, Stopped, nil},
		{"not applied", Report{Snapshot: &wire.Snapshot{Services: map[string]wire.ServiceSnapshot{}}}, NotApplied, nil},
		{"unreachable", Report{Err: errors.New("dial: refused")}, Unknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.rep.Snapshot != nil {
				tc.rep.Snapshot.Taken = t0
			}
			v := service(spec, "web", tc.rep, t0)
			if v.State != tc.want {
				t.Errorf("state = %s, want %s", v.State, tc.want)
			}
			if !slices.Equal(v.Problems, tc.problems) {
				t.Errorf("problems = %q, want %q", v.Problems, tc.problems)
			}
		})
	}
}

// TestStartingContainer covers web-app, which pi01 doesn't run, by what its
// unit says.
func TestStartingContainer(t *testing.T) {
	const missing = "web-app isn't on the host"
	failedTimer := func(s *wire.ServiceSnapshot) { s.Units[1].Active, s.Units[1].Result = "failed", "exit-code" }
	stoppedPod := func(s *wire.ServiceSnapshot) { s.Units[0].Active = "inactive" }
	for _, tc := range []struct {
		name string
		unit wire.UnitSnapshot
		// found is web-app's state in podman, or "" without the container.
		found    string
		edit     func(*wire.ServiceSnapshot)
		want     State
		starting bool
		problems []string
	}{
		{"activating", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "", nil, Starting, true, nil},
		{"created", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "created", nil, Starting, true, nil},
		{"initialized", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "initialized", nil, Starting, true, nil},
		{"waiting for another", wire.UnitSnapshot{Active: "inactive", Sub: "dead", Job: 7}, "", nil, Starting, true, nil},
		// The count of restarts lasts until the unit starts again.
		{"waiting after past restarts", wire.UnitSnapshot{Active: "inactive", Sub: "dead", Job: 7, Restarts: 3}, "", nil, Starting, true, nil},
		{"between attempts", wire.UnitSnapshot{Active: "activating", Sub: "auto-restart"}, "", nil, Degraded, false, []string{missing}},
		{"next attempt queued", wire.UnitSnapshot{Active: "activating", Sub: "auto-restart-queued", Restarts: 1, Job: 7}, "", nil, Degraded, false, []string{missing}},
		{"retrying", wire.UnitSnapshot{Active: "activating", Sub: "start", Restarts: 1, Job: 7}, "", nil, Degraded, false, []string{missing}},
		{"retrying, created", wire.UnitSnapshot{Active: "activating", Sub: "start", Restarts: 1, Job: 7}, "created", nil, Degraded, false, []string{"web-app is created"}},
		{"exited", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "exited", nil, Degraded, false, []string{"web-app is exited"}},
		{"failed", wire.UnitSnapshot{Active: "failed", Sub: "failed", Result: "exit-code"}, "", nil, Degraded, false, []string{missing, "web-app.service failed (exit-code)"}},
		{"nothing starting it", wire.UnitSnapshot{Active: "inactive", Sub: "dead"}, "", nil, Degraded, false, []string{missing}},
		{"created, nothing starting it", wire.UnitSnapshot{Active: "inactive", Sub: "dead"}, "created", nil, Degraded, false, []string{"web-app is created"}},
		{"next to a problem", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "", failedTimer, Degraded, true, []string{"web-backup.timer failed (exit-code)"}},
		{"stopped pod", wire.UnitSnapshot{Active: "inactive", Sub: "dead", Job: 7}, "", stoppedPod, Stopped, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			web := healthyWeb()
			if tc.found == "" {
				web.Containers = web.Containers[1:]
			} else {
				web.Containers[0].State, web.Containers[0].Health = tc.found, nil
			}
			tc.unit.Name = "web-app.service"
			web.Units = append(web.Units, tc.unit)
			if tc.edit != nil {
				tc.edit(&web)
			}
			v := service(testSpec(), "web", Report{Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": web}}}, t0)
			if v.State != tc.want {
				t.Errorf("state = %s, want %s", v.State, tc.want)
			}
			if app := v.Containers[0]; app.Starting != tc.starting {
				t.Errorf("web-app starting = %t, want %t", app.Starting, tc.starting)
			}
			if !slices.Equal(v.Problems, tc.problems) {
				t.Errorf("problems = %q, want %q", v.Problems, tc.problems)
			}
		})
	}
}

// TestStartingOneshot covers web-migrate, a one-shot container, before, while
// and after it runs.
func TestStartingOneshot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		unit  wire.UnitSnapshot
		found string
		want  State
	}{
		{"pulling its image", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "", Starting},
		{"created", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "created", Starting},
		{"waiting for another", wire.UnitSnapshot{Active: "inactive", Sub: "dead", Job: 7}, "", Starting},
		{"runs", wire.UnitSnapshot{Active: "activating", Sub: "start", Job: 7}, "running", Running},
		{"done", wire.UnitSnapshot{Active: "active", Sub: "exited"}, "", Running},
		{"failed", wire.UnitSnapshot{Active: "failed", Sub: "failed", Result: "exit-code"}, "", Degraded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			web := healthyWeb()
			if tc.found == "" {
				web.Containers = slices.Delete(web.Containers, 1, 2)
			} else {
				web.Containers[1].State = tc.found
			}
			tc.unit.Name = "web-migrate.service"
			web.Units = append(web.Units, tc.unit)
			v := service(testSpec(), "web", Report{Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": web}}}, t0)
			if v.State != tc.want {
				t.Errorf("state = %s, problems %q; want %s", v.State, v.Problems, tc.want)
			}
		})
	}
}

// startingReporter reports web with its app still starting.
type startingReporter struct{}

func (startingReporter) Report(context.Context, string) Report {
	web := healthyWeb()
	web.Containers = web.Containers[1:]
	web.Units = append(web.Units, wire.UnitSnapshot{Name: "web-app.service", Active: "activating", Sub: "start", Job: 7})
	return Report{Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": web}}}
}

func TestStartingPages(t *testing.T) {
	spec := testSpec()
	delete(spec.Services, "db")
	delete(spec.Services, "cache")
	s := &Server{Spec: spec, Reporter: startingReporter{}, Now: func() time.Time { return t0 }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/":             `<span class="state state-starting">starting</span>`,
		"/services/web": `<span>starting</span>`,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body := rec.Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("GET %s lacks %q", path, want)
		}
		for _, bad := range []string{"missing", "is-issue", "is-warn", "isn&#39;t on the host"} {
			if strings.Contains(body, bad) {
				t.Errorf("GET %s has %q", path, bad)
			}
		}
	}
}

func TestStaleSnapshot(t *testing.T) {
	reps := map[string]Report{"pi01": {Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": healthyWeb()}}}}
	for _, tc := range []struct {
		name    string
		age     time.Duration
		web, db State
		running int
	}{
		{"host's clock ahead", -time.Minute, Running, NotApplied, 1},
		{"late", 3 * time.Minute, Running, NotApplied, 1},
		{"at the limit", staleAfter, Running, NotApplied, 1},
		{"over the limit", staleAfter + time.Second, Unknown, Unknown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pd := pageData(testSpec(), reps, t0.Add(tc.age), "", "")
			got := map[string]State{}
			for _, svc := range pd.Hosts[0].Services {
				got[svc.Name] = svc.State
			}
			if got["web"] != tc.web || got["db"] != tc.db {
				t.Errorf("states = %v, want web %s and db %s", got, tc.web, tc.db)
			}
			if pd.RunningCount != tc.running {
				t.Errorf("running = %d, want %d", pd.RunningCount, tc.running)
			}
		})
	}
}

func TestServiceStats(t *testing.T) {
	rep := Report{
		Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": healthyWeb()}},
		Stats: &hlet.Stats{Services: map[string]hlet.ServiceStats{"web": {Total: []hlet.CgroupSample{
			{Time: t0, CPUUsec: 1_000_000, Memory: 100},
			{Time: t0.Add(5 * time.Second), CPUUsec: 2_000_000, Memory: 200, OOMKills: 1},
			{Time: t0.Add(10 * time.Second), CPUUsec: 2_500_000, Memory: 300, OOMKills: 1,
				CPUPressure: hlet.Pressure{Avg10: 1.5}, MemoryPressure: hlet.Pressure{Avg10: 2.5}, IOPressure: hlet.Pressure{Avg10: 3.5}},
		}}}},
	}
	v := service(testSpec(), "web", rep, t0)
	// 1s of CPU in 5s, then 0.5s in 5s.
	if !slices.Equal(v.CPUSeries, []float64{20, 10}) || v.CPU != 10 {
		t.Errorf("CPU = %v, series %v; want 10, [20 10]", v.CPU, v.CPUSeries)
	}
	if v.Memory != 300 || v.OOMKills != 1 || len(v.MemorySeries) != 3 {
		t.Errorf("memory = %d, OOM kills %d, series %v", v.Memory, v.OOMKills, v.MemorySeries)
	}
	if v.CPUPressure != 1.5 || v.MemoryPressure != 2.5 || v.IOPressure != 3.5 {
		t.Errorf("pressure = CPU %v, memory %v, I/O %v; want 1.5, 2.5, 3.5", v.CPUPressure, v.MemoryPressure, v.IOPressure)
	}
	if v.Backup != "local and offsite" || !v.Since.Equal(t0.Add(-2*time.Hour)) {
		t.Errorf("backup %q, since %v", v.Backup, v.Since)
	}
}

func TestServiceContainers(t *testing.T) {
	web := healthyWeb()
	web.Containers[0].Restarts = 3
	// Quadlet removed web-migrate once it exited.
	web.Containers = slices.Delete(web.Containers, 1, 2)
	web.Units = append(web.Units, wire.UnitSnapshot{Name: "web-migrate.service", Active: "active", Sub: "exited"})
	v := service(testSpec(), "web", Report{Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": web}}}, t0)

	var names []string
	for _, c := range v.Containers {
		names = append(names, c.Name)
	}
	if want := []string{"web-app", "web-migrate", "web-proxy"}; !slices.Equal(names, want) {
		t.Fatalf("containers = %q, want %q", names, want)
	}
	if app := v.Containers[0]; app.Restarts != 3 {
		t.Errorf("web-app restarts = %d, want 3", app.Restarts)
	}
	if migrate := v.Containers[1]; migrate.Found || migrate.State != "exited" {
		t.Errorf("web-migrate found = %v, state = %q; want its unit's state, exited", migrate.Found, migrate.State)
	}
}

// fakeReporter reports pi01 from a snapshot, and fails for pi02.
type fakeReporter struct {
	mu    sync.Mutex
	asked []string
}

func (f *fakeReporter) Report(_ context.Context, host string) Report {
	f.mu.Lock()
	f.asked = append(f.asked, host)
	f.mu.Unlock()
	if host == "pi02" {
		return Report{Err: errors.New("dial tcp: connection refused")}
	}
	return Report{
		Snapshot: &wire.Snapshot{Taken: t0, Services: map[string]wire.ServiceSnapshot{"web": healthyWeb()}},
		Stats: &hlet.Stats{
			Host: []hlet.HostSample{{Time: t0, Uptime: 1850400, Load: [3]float64{0.5, 0.4, 0.3}, MemTotal: 8 << 30, MemAvailable: 6 << 30, DiskTotal: 112 << 30, DiskFree: 48 << 30, VarTotal: 217 << 30, VarFree: 199 << 30, Temperature: 48312, RebootNeeded: true}},
			Services: map[string]hlet.ServiceStats{
				"web": {
					Total: []hlet.CgroupSample{
						{Time: t0.Add(-15 * time.Second), CPUUsec: 1_000_000, Memory: 220 << 20, Pids: 24},
						{Time: t0.Add(-10 * time.Second), CPUUsec: 1_400_000, Memory: 240 << 20, Pids: 24},
						{Time: t0.Add(-5 * time.Second), CPUUsec: 2_100_000, Memory: 256 << 20, Pids: 25},
						{Time: t0, CPUUsec: 2_600_000, Memory: 248 << 20, Cache: 512 << 20, Pids: 24},
					},
					Containers: map[string][]hlet.CgroupSample{
						"web-app": {
							{Time: t0.Add(-15 * time.Second), CPUUsec: 800_000, Memory: 180 << 20},
							{Time: t0.Add(-10 * time.Second), CPUUsec: 1_100_000, Memory: 196 << 20},
							{Time: t0.Add(-5 * time.Second), CPUUsec: 1_700_000, Memory: 210 << 20},
							{Time: t0, CPUUsec: 2_100_000, Memory: 204 << 20},
						},
						"web-proxy": {
							{Time: t0.Add(-15 * time.Second), CPUUsec: 200_000, Memory: 40 << 20},
							{Time: t0.Add(-10 * time.Second), CPUUsec: 300_000, Memory: 44 << 20},
							{Time: t0.Add(-5 * time.Second), CPUUsec: 400_000, Memory: 46 << 20},
							{Time: t0, CPUUsec: 500_000, Memory: 44 << 20},
						},
					},
				},
			},
		},
	}
}

func TestDisks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sample *hlet.HostSample
		want   []DiskView
	}{
		{"no sample", nil, nil},
		{"one disk", &hlet.HostSample{DiskTotal: 100, DiskFree: 25}, []DiskView{{"", 100, 25}}},
		{"/var on its own", &hlet.HostSample{DiskTotal: 100, DiskFree: 25, VarTotal: 200, VarFree: 150}, []DiskView{{"/", 100, 25}, {"/var", 200, 150}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (HostView{Latest: tc.sample}).Disks(); !slices.Equal(got, tc.want) {
				t.Errorf("Disks() = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := (DiskView{Total: 200, Free: 150}).Percent(); got != 25 {
		t.Errorf("Percent() = %v, want 25", got)
	}
}

func TestPages(t *testing.T) {
	rep := &fakeReporter{}
	s := &Server{Spec: testSpec(), Reporter: rep, Now: func() time.Time { return t0 }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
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

	code, body := get("/")
	if code != http.StatusOK {
		t.Fatalf("GET / = %d", code)
	}
	for _, want := range []string{
		`up-poll`, `href="/services/web"`, `state-running`, // web runs
		`href="/services/db"`, `not applied`, // pi01 doesn't report db
		`hlet unreachable: dial tcp: connection refused`, `state-unknown`, // pi02 is down
		`48°C`, `reboot needed`, `read-only`, `disk /var `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / lacks %q", want)
		}
	}
	// console runs no services: no hlet to ask.
	slices.Sort(rep.asked)
	if !slices.Equal(rep.asked, []string{"pi01", "pi02"}) {
		t.Errorf("asked %v, want pi01 and pi02", rep.asked)
	}

	code, body = get("/hosts/pi01")
	if code != http.StatusOK {
		t.Fatalf("GET /hosts/pi01 = %d", code)
	}
	for _, want := range []string{"Disk /<", "Disk /var<", bytes(199<<30) + " free"} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /hosts/pi01 lacks %q", want)
		}
	}

	code, body = get("/services/web")
	if code != http.StatusOK {
		t.Fatalf("GET /services/web = %d", code)
	}
	for _, want := range []string{"web-app", "1.2.3", "healthy", "web-proxy", "sidecar", "web-pod.service", "2h ago", "local and offsite", "https://web.example.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /services/web lacks %q", want)
		}
	}
	if strings.Contains(body, "web-infra") {
		t.Error("GET /services/web lists the infra container")
	}

	if code, _ := get("/services/nope"); code != http.StatusNotFound {
		t.Errorf("GET /services/nope = %d, want 404", code)
	}
	if code, body := get("/static/unpoly/unpoly.min.js"); code != http.StatusOK || len(body) < 1000 {
		t.Errorf("GET unpoly.min.js = %d, %d bytes", code, len(body))
	}
}

// TestSignedInUser checks that pages show the user the proxy names, and ignore
// the header without a proxy signing users in.
func TestSignedInUser(t *testing.T) {
	for _, tc := range []struct {
		name, userHeader, sent string
		shown                  bool
	}{
		{"signed in", "X-Remote-User", "al<ice", true},
		{"no user", "X-Remote-User", "", false},
		{"without sign-in", "", "al<ice", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{Spec: testSpec(), Reporter: &fakeReporter{}, Now: func() time.Time { return t0 }, UserHeader: tc.userHeader, LogoutPath: "/logout"}
			h, err := s.Handler()
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/", "/hosts/pi01", "/services/web"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if tc.sent != "" {
					req.Header.Set("X-Remote-User", tc.sent)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				body := rec.Body.String()
				for _, want := range []string{"Signed in as al&lt;ice", `action="/logout"`} {
					if strings.Contains(body, want) != tc.shown {
						t.Errorf("GET %s has %q: %t, want %t", path, want, !tc.shown, tc.shown)
					}
				}
			}
		})
	}
}

func TestWorkbenchRoutesAndCapabilities(t *testing.T) {
	s := &Server{Spec: testSpec(), Reporter: &fakeReporter{}, Now: func() time.Time { return t0 }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.String()
	}

	// Overview includes sidebar with hl logo and host links.
	code, body := get("/")
	if code != http.StatusOK {
		t.Fatalf("GET / = %d", code)
	}
	for _, want := range []string{
		`<title>Fleet · hl</title>`, `/static/icon.png`,
		`href="/hosts/pi01"`, `href="/hosts/pi02"`,
		`reboot needed`, `Read-only host`,
		`hlet unreachable: dial tcp: connection refused`,
		`<svg class="spark"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / lacks %q", want)
		}
	}

	// Static assets are served.
	if code, _ := get("/static/icon.png"); code != http.StatusOK {
		t.Errorf("GET /static/icon.png = %d, want 200", code)
	}
	if code, body := get("/static/app.js"); code != http.StatusOK || !strings.Contains(body, "initScrollPreservation") {
		t.Errorf("GET /static/app.js = %d, len=%d", code, len(body))
	}

	// Host overview page renders host bars and its services.
	code, body = get("/hosts/pi01")
	if code != http.StatusOK {
		t.Fatalf("GET /hosts/pi01 = %d", code)
	}
	for _, want := range []string{`Services on pi01`, `48°C`, `reboot`, `href="/services/web"`, `href="/services/db"`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /hosts/pi01 lacks %q", want)
		}
	}

	// Host with no services (console) or unknown host returns 404.
	if code, _ := get("/hosts/console"); code != http.StatusNotFound {
		t.Errorf("GET /hosts/console = %d, want 404", code)
	}
	if code, _ := get("/hosts/nope"); code != http.StatusNotFound {
		t.Errorf("GET /hosts/nope = %d, want 404", code)
	}

	// Service page renders spec-derived disabled controls and per-container sparklines.
	code, body = get("/services/web")
	if code != http.StatusOK {
		t.Fatalf("GET /services/web = %d", code)
	}
	if !strings.Contains(body, `Restart</button>`) || !strings.Contains(body, `Stop is disabled by spec`) {
		t.Errorf("GET /services/web missing expected spec-derived action buttons")
	}
	if !strings.Contains(body, `204.0 MiB`) || !strings.Contains(body, `44.0 MiB`) {
		t.Errorf("GET /services/web missing per-container memory stats")
	}
	// The peak is the most memory sampled in the hour, and cache apart.
	if !strings.Contains(body, `248.0 MiB <span class="muted">/ peak 256.0 MiB · 512.0 MiB cache</span>`) {
		t.Errorf("GET /services/web missing memory, sampled peak and cache")
	}

	code, body = get("/services/cache")
	if code != http.StatusOK {
		t.Fatalf("GET /services/cache = %d", code)
	}
	if !strings.Contains(body, `Read-only host`) {
		t.Errorf("GET /services/cache missing read-only host guardrail")
	}
}

func TestStalePages(t *testing.T) {
	s := &Server{Spec: testSpec(), Reporter: &fakeReporter{}, Now: func() time.Time { return t0.Add(42 * time.Minute) }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/hosts/pi01", "/services/web"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		if !strings.Contains(body, `last report is too old: 42m ago`) {
			t.Errorf("GET %s doesn't say that the report is old", path)
		}
		if !strings.Contains(body, `<span class="state state-unknown">unknown</span>`) {
			t.Errorf("GET %s doesn't show the state as unknown", path)
		}
		if strings.Contains(body, "unreachable") {
			t.Errorf("GET %s says that the host is unreachable", path)
		}
		if path == "/hosts/pi01" && !strings.Contains(body, `>old report</span>`) {
			t.Errorf("GET %s shows the host as online without saying its report is old", path)
		}
	}
}

// oomReporter reports what fakeReporter does, with two OOM kills in web.
type oomReporter struct{ fakeReporter }

func (o *oomReporter) Report(ctx context.Context, host string) Report {
	rep := o.fakeReporter.Report(ctx, host)
	if rep.Stats != nil {
		total := rep.Stats.Services["web"].Total
		total[len(total)-1].OOMKills = 2
	}
	return rep
}

func TestServiceTable(t *testing.T) {
	spec := testSpec()
	web := spec.Services["web"]
	web.MTLS = &SpecMTLS{Callers: []string{"billing"}}
	spec.Services["web"] = web
	s := &Server{Spec: spec, Reporter: &oomReporter{}, Now: func() time.Time { return t0 }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	// table returns the first table of services on a page.
	table := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		_, rest, _ := strings.Cut(rec.Body.String(), `<table class="data-table svc-table">`)
		got, _, ok := strings.Cut(rest, "</table>")
		if rec.Code != http.StatusOK || !ok {
			t.Fatalf("GET %s = %d, with no whole table of services", path, rec.Code)
		}
		return got
	}

	// pi01 is the first host on the fleet page.
	fleet, host := table("/"), table("/hosts/pi01")
	if fleet != host {
		t.Errorf("the fleet page shows pi01's services as:\n%s\nand its own page as:\n%s", fleet, host)
	}
	for _, want := range []string{"CPU (1h)</th>", "Memory (1h)</th>", ">2 OOM kills</div>"} {
		if !strings.Contains(host, want) {
			t.Errorf("the table lacks %q", want)
		}
	}
	if strings.Contains(host, "billing") {
		t.Error("the table lists web's callers")
	}
}
