package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

func TestRestartRestartsMainUnits(t *testing.T) {
	fx := newFixture(t)
	s := fx.baseSpec()
	s.units[0].Main = true
	fx.apply(s, false)
	fx.units()

	if err := fx.agent.Restart(context.Background(), []string{bundle.ScopeHost}); err != nil {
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

	err := fx.agent.Restart(context.Background(), []string{bundle.ScopeHost, "svc"})
	if err == nil || !strings.Contains(err.Error(), "svc has no main unit") {
		t.Errorf("err = %v, want svc has no main unit", err)
	}
	assertEqual(t, "units", fx.units(), []string(nil))
}
