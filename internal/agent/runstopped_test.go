package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

func stoppedRun(name string) bundle.StoppedRun {
	return bundle.StoppedRun{Scope: bundle.ScopeHost, Unit: bundle.Unit{Manager: bundle.Manager{Init: bundle.InitD}, Name: name}}
}

func TestRunStoppedStopsMainUnitsAroundTheUnit(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	s.units[1].Main = true
	fx.apply(s, false)
	fx.units()
	fx.write("/etc/init.d/S50restore", fx.script("S50restore"), 0o755)

	if err := fx.agent.RunStopped(context.Background(), stoppedRun("S50restore")); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "units", fx.units(), []string{
		"S15firewall stop", "S99tool stop",
		"S50restore start",
		"S99tool start", "S15firewall start",
	})
}

func TestFailedRunStoppedLeavesMainUnitsStopped(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()
	fx.write("/etc/init.d/S50restore", fx.script("S50restore")+"exit 1\n", 0o755)

	err := fx.agent.RunStopped(context.Background(), stoppedRun("S50restore"))
	if err == nil || !strings.Contains(err.Error(), "host stays stopped") {
		t.Errorf("err = %v, want host stays stopped", err)
	}
	assertEqual(t, "units", fx.units(), []string{"S99tool stop", "S50restore start"})
}

func TestRunStoppedWithoutMainUnitStopsNothing(t *testing.T) {
	fx := newFixture(t)
	fx.apply(fx.baseSpec(), false)
	fx.units()
	fx.write("/etc/init.d/S50restore", fx.script("S50restore"), 0o755)

	err := fx.agent.RunStopped(context.Background(), stoppedRun("S50restore"))
	if err == nil || !strings.Contains(err.Error(), "host has no main unit") {
		t.Errorf("err = %v, want host has no main unit", err)
	}
	assertEqual(t, "units", fx.units(), []string(nil))
}

func TestRunStoppedKeepsMainUnitsStopped(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()
	fx.write("/etc/init.d/S50backup", fx.script("S50backup"), 0o755)

	r := stoppedRun("S50backup")
	r.KeepStopped = true
	if err := fx.agent.RunStopped(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "units", fx.units(), []string{"S99tool stop", "S50backup start"})
}

func TestHoldMainLeavesMainUnitsAlone(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	res := s.resolved()
	res.HoldMain = true
	rep, err := fx.reconcile(res, s.blobs(), false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "actions", rep.Actions, []bundle.Action{{Unit: "S15firewall", Verb: "start"}})
	assertEqual(t, "units", fx.units(), []string{"S15firewall start"})
}
