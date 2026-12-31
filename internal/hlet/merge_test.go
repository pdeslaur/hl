package hlet

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/wire"
)

// A client merging what /stats?since= serves after its newest sample holds
// what /stats alone would serve, whichever polls it misses or repeats, as
// services and containers come and go and samples age out.
func TestMergeMatchesFullStats(t *testing.T) {
	root := fakeHost(t)
	s := sampler(root)
	s.Keep = 3
	srv := httptest.NewServer(Handler(filepath.Join(root, "/run/hlet/snapshot.json"), s, nil))
	defer srv.Close()
	fetch := func(since time.Time) Stats {
		t.Helper()
		u := srv.URL + "/stats"
		if !since.IsZero() {
			u += "?since=" + url.QueryEscape(since.Format(time.RFC3339Nano))
		}
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %s", u, resp.Status)
		}
		var st Stats
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	encode := func(st Stats) string {
		t.Helper()
		b, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var held Stats
	poll := func() {
		t.Helper()
		var since time.Time
		if n := len(held.Host); n > 0 {
			since = held.Host[n-1].Time
		}
		held = held.Merge(fetch(since))
		if got, want := encode(held), encode(fetch(time.Time{})); got != want {
			t.Fatalf("merged:\n got %s\nwant %s", got, want)
		}
	}

	app := wire.ContainerSnapshot{Name: "svc-app", State: "running", CgroupPath: appCgroup}
	steps := []struct {
		services map[string]wire.ServiceSnapshot
		polls    int
	}{
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 1},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 2},
		// Polls missed while the container stops.
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}}, polls: 0},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}}, polls: 1},
		{services: map[string]wire.ServiceSnapshot{}, polls: 1},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 1},
		// More missed than kept.
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 0},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 0},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 0},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc", Containers: []wire.ContainerSnapshot{app}}}, polls: 0},
		{services: map[string]wire.ServiceSnapshot{"svc": {User: "svc"}}, polls: 1},
	}
	t0 := time.Unix(1000, 0).UTC()
	for i, step := range steps {
		writeSnapshot(t, root, wire.Snapshot{Services: step.services})
		if err := s.Sample(t0.Add(time.Duration(i) * 5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		for range step.polls {
			poll()
		}
		// Without these samples, the steps would only merge the host's.
		if svc := held.Services["svc"]; i == 0 && (len(svc.Total) == 0 || len(svc.Containers["svc-app"]) == 0) {
			t.Fatalf("svc's samples after the first poll = %+v, want its own and svc-app's", svc)
		}
	}
	if got := fetch(held.Host[len(held.Host)-1].Time); len(got.Host) != 0 || len(got.Services) != 0 {
		t.Errorf("stats since the newest sample = %+v, want none", got)
	}
}

// An hlet that ignores since serves every sample without Oldest: the client
// replaces what it holds.
func TestMergeWithoutOldest(t *testing.T) {
	t0 := time.Unix(1000, 0).UTC()
	held := Stats{Oldest: t0, Host: []HostSample{{Time: t0}, {Time: t0.Add(5 * time.Second)}}}
	full := Stats{Host: []HostSample{{Time: t0.Add(5 * time.Second)}, {Time: t0.Add(10 * time.Second)}}}
	got := held.Merge(full)
	if len(got.Host) != 2 || !got.Host[0].Time.Equal(t0.Add(5*time.Second)) {
		t.Errorf("merged host samples = %+v, want the full response's", got.Host)
	}
}

func TestStatsBadSince(t *testing.T) {
	root := fakeHost(t)
	srv := httptest.NewServer(Handler(filepath.Join(root, "/run/hlet/snapshot.json"), sampler(root), nil))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/stats?since=yesterday")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("GET /stats?since=yesterday = %s, want 400", resp.Status)
	}
}
