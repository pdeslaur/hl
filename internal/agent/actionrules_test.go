package agent

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/hlet"
	"github.com/pdeslaur/hl/pod"
)

const (
	restartUnit = "/etc/systemd/system/hl-restart@svc.service"
	stopUnit    = "/etc/systemd/system/hl-stop@svc.service"
	restartRule = "/etc/polkit-1/rules.d/50-hl-restart@svc.rules"
	stopRule    = "/etc/polkit-1/rules.d/50-hl-stop@svc.rules"

	containerUnit = "/etc/systemd/system/hl-restart@svc:svc-vpn.service"
	containerRule = "/etc/polkit-1/rules.d/50-hl-restart@svc:svc-vpn.rules"
)

var reloadPolkit = strings.Join(polkitReload, " ")

// actionSpec is svc's bundle with files at paths.
func actionSpec(paths ...string) spec {
	s := spec{scope: "svc", files: map[string]file{}}
	for _, p := range paths {
		s.files[p] = file{data: p, mode: 0o644}
	}
	return s
}

// newActionsFixture is a host where hlet may restart and stop svc.
func newActionsFixture(t *testing.T) (*fixture, *fakeSystem) {
	t.Helper()
	fx, sys := newSystemdFixture(t)
	fx.apply(actionSpec(restartUnit, stopUnit, restartRule, stopRule), false)
	sys.take()
	return fx, sys
}

func (fx *fixture) assertPresent(p string) {
	fx.t.Helper()
	if _, err := os.Stat(filepath.Join(fx.root, p)); err != nil {
		fx.t.Errorf("%s: %v, want it kept", p, err)
	}
}

// The agent can't import the module, so it has its own copy of the paths. The
// module adds each unit before the rule allowing it, as the agent writes files
// in order.
func TestActionRulesMatchModule(t *testing.T) {
	b := &bundle.Bundle{}
	h := &hlet.HLet{Actions: []string{"restart", "stop"}}
	mb := modules.NewBuilder(b, "svc", map[string]string{})
	if err := h.Extend(modules.Service{Name: "svc"}, nil, mb); err != nil {
		t.Fatal(err)
	}
	p := &pod.Pod{Name: "svc"}
	p.Add(&pod.Container{Name: "svc-vpn"})
	if err := h.Finish(modules.Service{Name: "svc"}, p, mb); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range b.Files {
		paths = append(paths, f.Path)
	}
	assertEqual(t, "paths", paths, []string{restartUnit, restartRule, stopUnit, stopRule, containerUnit, containerRule})
	for unit, rule := range map[string]string{
		restartUnit:   restartRule,
		stopUnit:      stopRule,
		containerUnit: containerRule,
		"/etc/systemd/system/hl-snapshot.service": "",
		"/etc/systemd/system/svc.service":         "",
	} {
		assertEqual(t, "rule of "+unit, actionRule(unit), rule)
	}
	for _, p := range paths {
		assertEqual(t, p+" is a rule", isActionRule(p), strings.HasSuffix(p, ".rules"))
	}
}

// polkit forgets a revoked action's rule before its unit's file goes.
func TestRevokedActionRemovesRuleFirst(t *testing.T) {
	fx, sys := newActionsFixture(t)
	reloads := 0
	sys.running = func(cmd string) {
		if cmd == reloadPolkit {
			reloads++
			fx.assertMissing(stopRule)
			fx.assertPresent(stopUnit)
		}
	}
	fx.apply(actionSpec(restartUnit, restartRule), false)
	assertEqual(t, "reloads", reloads, 1)
	fx.assertMissing(stopUnit)
	fx.assertPresent(restartRule)
	fx.assertPresent(restartUnit)

	fx.apply(actionSpec(restartUnit, restartRule), false)
	assertEqual(t, "reloads after a second apply", reloads, 1)
}

// A container that leaves the spec, or whose service no longer allows restart,
// loses its rule, then its unit's file.
func TestRevokedContainerRemovesRuleFirst(t *testing.T) {
	for name, left := range map[string][]string{
		"container removed": {restartUnit, restartRule},
		"restart removed":   nil,
	} {
		t.Run(name, func(t *testing.T) {
			fx, sys := newSystemdFixture(t)
			fx.apply(actionSpec(restartUnit, restartRule, containerUnit, containerRule), false)
			sys.take()
			sys.running = func(cmd string) {
				if cmd == reloadPolkit {
					fx.assertPresent(containerUnit)
				}
			}
			fx.apply(actionSpec(left...), false)
			if !slices.Contains(sys.take(), reloadPolkit) {
				t.Error("polkit wasn't reloaded")
			}
			fx.assertMissing(containerRule)
			fx.assertMissing(containerUnit)
			for _, p := range left {
				fx.assertPresent(p)
			}
		})
	}
}

// While polkit may still hold a rule, its unit's file stays, and the next apply
// tries again.
func TestFailedPolkitReloadKeepsUnit(t *testing.T) {
	fx, sys := newActionsFixture(t)
	sys.fail[reloadPolkit] = true
	empty := &wire.Resolved{Host: "test", Scope: "svc"}
	if _, err := fx.reconcile(empty, &blobs{}, false); err == nil {
		t.Error("a failed reload wasn't reported")
	}
	fx.assertPresent(restartUnit)
	fx.assertPresent(stopUnit)

	sys.fail[reloadPolkit] = false
	if _, err := fx.reconcile(empty, &blobs{}, false); err != nil {
		t.Fatal(err)
	}
	fx.assertMissing(restartUnit)
	fx.assertMissing(stopUnit)
	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "manifest files", len(m.Files), 0)
}

// A rule that can't be deleted keeps its unit too: here, a directory with a file
// in it took the rule's place.
func TestFailedRuleRemovalKeepsUnit(t *testing.T) {
	fx, _ := newActionsFixture(t)
	if err := os.Remove(filepath.Join(fx.root, stopRule)); err != nil {
		t.Fatal(err)
	}
	fx.write(stopRule+"/file", "", 0o644)
	s := actionSpec(restartUnit, restartRule)
	if _, err := fx.reconcile(s.resolved(), s.blobs(), false); err == nil {
		t.Error("a failed removal wasn't reported")
	}
	fx.assertPresent(stopUnit)
	m, err := fx.agent.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "manifest files", slices.Sorted(maps.Keys(m.Files)), []string{restartRule, stopRule, restartUnit, stopUnit})
}
