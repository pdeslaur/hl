package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/wire"
)

func TestRestartRestartsMainUnits(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()

	if err := fx.agent.Restart(context.Background(), []string{wire.ScopeHost}); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "units", fx.units(), []string{"S99tool restart"})
}

func TestRestartWithoutMainUnitRestartsNothing(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()

	err := fx.agent.Restart(context.Background(), []string{wire.ScopeHost, "svc"})
	if err == nil || !strings.Contains(err.Error(), "svc has no main unit") {
		t.Errorf("err = %v, want svc has no main unit", err)
	}
	assertEqual(t, "units", fx.units(), []string(nil))
}

// Restarting a container runs its unit alone, in its service's user manager.
func TestRestartContainer(t *testing.T) {
	fx, sys := newSystemdFixture(t)
	writeWaitManifest(t, fx)
	sys.users["svc"] = [2]int{2001, 2001}

	if err := fx.agent.RestartContainer(t.Context(), "svc", "svc-vpn"); err != nil {
		t.Fatal(err)
	}
	cmds := sys.take()
	if len(cmds) != 1 || !strings.Contains(cmds[0], "svc") || !strings.HasSuffix(cmds[0], " restart svc-vpn.service") {
		t.Errorf("ran %q, want svc's manager to restart svc-vpn.service alone", cmds)
	}
}

func TestRestartContainerRefused(t *testing.T) {
	for _, tc := range []struct{ name, scope, container string }{
		{"unknown", "svc", "svc-gone"},
		{"another scope's", "svc", "web-app"},
		{"of an unknown scope", "other", "svc-app"},
		{"the pod", "svc", "svc-pod"},
		{"a unit that isn't a container", "svc", "podman-auto-update.timer"},
		{"by its key", "svc", "app"},
		{"empty", "svc", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, sys := newSystemdFixture(t)
			writeWaitManifest(t, fx)
			err := fx.agent.RestartContainer(t.Context(), tc.scope, tc.container)
			if want := tc.scope + " has no container " + tc.container + " to restart"; err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
			assertEqual(t, "commands", sys.take(), []string(nil))
		})
	}
}

func TestStopStopsMainUnitsInReverse(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	s.units[1].Main = true
	fx.apply(s, false)
	fx.units()

	if err := fx.agent.Stop(context.Background(), []string{wire.ScopeHost}); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "units", fx.units(), []string{"S15firewall stop", "S99tool stop"})
}

func TestStopWithoutMainUnitStopsNothing(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()

	err := fx.agent.Stop(context.Background(), []string{wire.ScopeHost, "svc"})
	if err == nil || !strings.Contains(err.Error(), "svc has no main unit to stop") {
		t.Errorf("err = %v, want svc has no main unit to stop", err)
	}
	assertEqual(t, "units", fx.units(), []string(nil))
}
