package agent

import (
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// podSpec is a pod and a container part of it, each with a file of its own.
func (fx *fixture) podSpec() spec {
	return spec{
		files: map[string]file{
			"/etc/init.d/S50pod":    {data: fx.script("S50pod"), mode: 0o755, unit: "S50pod"},
			"/etc/init.d/S60proxy":  {data: fx.script("S60proxy"), mode: 0o755, unit: "S60proxy"},
			"/data/pod.conf":        {data: "pod v1", mode: 0o644, unit: "S50pod"},
			"/data/Caddyfile.proxy": {data: "proxy v1", mode: 0o644, unit: "S60proxy"},
		},
		units: []bundle.Unit{
			{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50pod", OnChange: bundle.Restart, Main: true},
			{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S60proxy", OnChange: bundle.Restart, PartOf: "S50pod"},
		},
	}
}

func TestPartOfRestartsAloneWhenOnlyItsFilesChanged(t *testing.T) {
	fx := newFixture(t)
	s := fx.podSpec()
	rep := fx.apply(s, false)
	assertEqual(t, "first apply", rep.Actions, []wire.Action{{Unit: "S50pod", Verb: "restart"}})
	assertEqual(t, "units on first apply", fx.units(), []string{"S50pod restart"})

	s.files["/data/Caddyfile.proxy"] = file{data: "proxy v2", mode: 0o644, unit: "S60proxy"}
	rep = fx.apply(s, false)
	assertEqual(t, "actions", rep.Actions, []wire.Action{{Unit: "S50pod", Verb: "start"}, {Unit: "S60proxy", Verb: "restart"}})
	assertEqual(t, "units", fx.units(), []string{"S50pod start", "S60proxy restart"})

	rep = fx.apply(s, false)
	assertEqual(t, "actions when nothing changed", rep.Actions, []wire.Action{{Unit: "S50pod", Verb: "start"}})
}

func TestPartOfRestartsWithItsPod(t *testing.T) {
	fx := newFixture(t)
	s := fx.podSpec()
	fx.apply(s, false)
	fx.units()

	s.files["/data/pod.conf"] = file{data: "pod v2", mode: 0o644, unit: "S50pod"}
	s.files["/data/Caddyfile.proxy"] = file{data: "proxy v2", mode: 0o644, unit: "S60proxy"}
	rep := fx.apply(s, false)
	assertEqual(t, "actions", rep.Actions, []wire.Action{{Unit: "S50pod", Verb: "restart"}})
	assertEqual(t, "units", fx.units(), []string{"S50pod restart"})
}

func TestHoldMainLeavesPartOfAlone(t *testing.T) {
	fx := newFixture(t)
	s := fx.podSpec()
	fx.apply(s, false)
	fx.units()

	s.files["/data/Caddyfile.proxy"] = file{data: "proxy v2", mode: 0o644, unit: "S60proxy"}
	res := s.resolved()
	res.HoldMain = true
	rep, err := fx.reconcile(res, s.blobs(), false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "actions", rep.Actions, []wire.Action(nil))
	assertEqual(t, "units", fx.units(), []string(nil))
}
