package agent

import (
	"context"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

func TestStatus(t *testing.T) {
	fx := newFixture(t)
	fx.apply(fx.baseSpec(), false)
	// The firewall's rules are gone: its status fails.
	fx.write("/etc/init.d/S15firewall", "#!/bin/sh\n[ \"$1\" != status ]\n", 0o755)

	statuses, err := fx.agent.Status(context.Background(), []string{bundle.ScopeHost, "svc"})
	if err != nil {
		t.Fatal(err)
	}
	host, svc := statuses[0], statuses[1]
	if host.Applied.IsZero() {
		t.Error("host: applied is zero")
	}
	initd := bundle.Manager{Init: bundle.InitD}
	assertEqual(t, "host units", host.Units, []bundle.UnitStatus{
		{Name: "S99tool", Manager: initd, Active: "active"},
		{Name: "S15firewall", Manager: initd, Active: "inactive"},
	})
	assertEqual(t, "svc", *svc, bundle.Status{Scope: "svc"})
}

func TestStatusBeforeFirstApply(t *testing.T) {
	fx := newFixture(t)
	statuses, err := fx.agent.Status(context.Background(), []string{bundle.ScopeHost})
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "host", *statuses[0], bundle.Status{Scope: bundle.ScopeHost})
}

func TestStatusRecordsManagerErrors(t *testing.T) {
	fx := newFixture(t)
	fx.apply(fx.baseSpec(), false)
	delete(fx.agent.Drivers, bundle.InitD)

	statuses, err := fx.agent.Status(context.Background(), []string{bundle.ScopeHost})
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "errors", statuses[0].Errors, []string{"no driver for initd"})
}
