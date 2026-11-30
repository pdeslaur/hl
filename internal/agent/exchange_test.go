package agent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// Two services in one exchange reload each manager once, then run each
// service's units in order.
func TestTwoServicesInOneExchange(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	a, ab := namedSvcSpec("a")
	b, bb := namedSvcSpec("b")
	all := &blobs{entries: append(ab.entries, bb.entries...)}

	reps, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{a, b}, all, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 2 || reps[0].Scope != "a" || reps[1].Scope != "b" {
		t.Fatalf("reports = %+v, want a then b", reps)
	}
	var cmds []string
	for _, c := range sys.take() {
		if strings.HasPrefix(c, "systemctl") && !strings.Contains(c, "is-active") {
			cmds = append(cmds, c)
		}
	}
	// User managers reload concurrently, in no set order.
	slices.Sort(cmds[1:3])
	assertEqual(t, "reloads", cmds[:3], []string{
		"systemctl daemon-reload",
		"systemctl --user -M a@.host daemon-reload",
		"systemctl --user -M b@.host daemon-reload",
	})
	for _, s := range []string{"a", "b"} {
		assertEqual(t, s+" units", ofService(cmds[3:], s), []string{
			"systemctl enable --no-reload network-" + s + ".service",
			"systemctl restart network-" + s + ".service",
			"systemctl --user -M " + s + "@.host restart " + s + "-pod.service",
			"systemctl enable --no-reload " + s + "-netns-bind.service",
			"systemctl start " + s + "-netns-bind.service",
		})
	}
	assertEqual(t, "unit commands", len(cmds), 13)

	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Scopes["a"]; !ok {
		t.Error("manifest lacks scope a")
	}
	if _, ok := m.Scopes["b"]; !ok {
		t.Error("manifest lacks scope b")
	}
	assertEqual(t, "manifest files", len(m.Files), len(a.Files)+len(b.Files))
}

func TestPathInTwoBundlesIsRejected(t *testing.T) {
	fx := newFixture(t)
	host := fx.baseSpec().resolved()
	svc := spec{scope: "svc", files: map[string]file{"/data/tool.conf": {data: "x", mode: 0o644}}}.resolved()

	_, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{host, svc}, &blobs{}, true)
	if err == nil || !strings.Contains(err.Error(), "/data/tool.conf is in both host and svc") {
		t.Fatalf("err = %v, want a conflict", err)
	}
}

func TestScopeSentTwiceIsRejected(t *testing.T) {
	fx := newFixture(t)
	a := spec{scope: "svc", files: map[string]file{"/a": {data: "a", mode: 0o644}}}.resolved()
	b := spec{scope: "svc", files: map[string]file{"/b": {data: "b", mode: 0o644}}}.resolved()

	_, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{a, b}, &blobs{}, true)
	if err == nil || !strings.Contains(err.Error(), "scope svc is sent twice") {
		t.Fatalf("err = %v, want a duplicate scope", err)
	}
}

// A file moving from the host layer to a service in one exchange is handed
// over, not removed by the scope it left.
func TestFileMovesScope(t *testing.T) {
	fx := newFixture(t)
	host := fx.baseSpec()
	fx.apply(host, false)
	fx.units()

	moved := host.files["/data/tool.conf"]
	delete(host.files, "/data/tool.conf")
	moved.unit = ""
	svc := spec{scope: "svc", files: map[string]file{"/data/tool.conf": moved}}

	reps, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{host.resolved(), svc.resolved()}, &blobs{}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "host changes", changes(reps[0]), []string(nil))
	assertEqual(t, "svc changes", changes(reps[1]), []string{"adopt /data/tool.conf"})
	assertEqual(t, "tool.conf", fx.read("/data/tool.conf"), "a=1\n")

	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "scope", m.Files["/data/tool.conf"].Scope, "svc")
}

// Every bundle is planned before anything changes: an error in the second
// leaves the first unapplied.
func TestPlanErrorChangesNothing(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	host := fx.baseSpec()
	svc, b := svcSpec()
	sys.users["svc"] = [2]int{os.Getuid() + 1, os.Getgid()}

	_, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{host.resolved(), svc}, b, false)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("svc: user svc exists with uid %d", os.Getuid()+1)) {
		t.Fatalf("err = %v, want the uid mismatch", err)
	}
	if _, err := os.Stat(fx.root + "/data/tool.conf"); !os.IsNotExist(err) {
		t.Errorf("host layer was applied: %v", err)
	}
}

// ofService returns the commands acting on service s's units.
func ofService(cmds []string, s string) []string {
	var out []string
	for _, c := range cmds {
		if strings.Contains(c, "-"+s+".service") || strings.Contains(c, " "+s+"@.host ") || strings.Contains(c, " "+s+"-") {
			out = append(out, c)
		}
	}
	return out
}

// User managers reload concurrently, after the system manager: a's reload
// only returns once b's has started, which would time out if they ran one
// after the other.
func TestUserManagersReloadConcurrently(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	a, ab := namedSvcSpec("a")
	b, bb := namedSvcSpec("b")
	all := &blobs{entries: append(ab.entries, bb.entries...)}

	var mu sync.Mutex
	systemReloaded := false
	bStarted := make(chan struct{})
	sys.running = func(cmd string) {
		mu.Lock()
		if cmd == "systemctl daemon-reload" {
			systemReloaded = true
		} else if strings.HasSuffix(cmd, "@.host daemon-reload") && !systemReloaded {
			t.Errorf("%s ran before the system manager's reload", cmd)
		}
		mu.Unlock()
		switch cmd {
		case "systemctl --user -M b@.host daemon-reload":
			close(bStarted)
		case "systemctl --user -M a@.host daemon-reload":
			select {
			case <-bStarted:
			case <-time.After(5 * time.Second):
				t.Error("a's manager reloaded alone: b's reload never started")
			}
		}
	}

	if _, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{a, b}, all, false); err != nil {
		t.Fatal(err)
	}
}

// A service's units don't wait for another's: a's pod only starts once b's
// has, which would time out if they ran one after the other. The host
// layer's units still run before any service's.
func TestServiceUnitsRunConcurrently(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	host := spec{scope: wire.ScopeHost, units: []bundle.Unit{
		{Manager: bundle.Manager{Init: bundle.Systemd}, Name: "host-net.service", OnChange: bundle.Start},
	}}.resolved()
	a, ab := namedSvcSpec("a")
	b, bb := namedSvcSpec("b")
	all := &blobs{entries: append(ab.entries, bb.entries...)}

	var mu sync.Mutex
	hostStarted := false
	bStarted := make(chan struct{})
	sys.running = func(cmd string) {
		mu.Lock()
		if cmd == "systemctl start host-net.service" {
			hostStarted = true
		} else if strings.Contains(cmd, "-pod.service") && !hostStarted {
			t.Errorf("%s ran before the host layer's units", cmd)
		}
		mu.Unlock()
		switch cmd {
		case "systemctl --user -M b@.host restart b-pod.service":
			close(bStarted)
		case "systemctl --user -M a@.host restart a-pod.service":
			select {
			case <-bStarted:
			case <-time.After(5 * time.Second):
				t.Error("a's pod waited for b's units, which never started")
			}
		}
	}

	if _, err := fx.agent.Reconcile(context.Background(), []*wire.Resolved{host, a, b}, all, false); err != nil {
		t.Fatal(err)
	}
}
