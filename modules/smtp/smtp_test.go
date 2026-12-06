package smtp

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/pod"
)

func extend(t *testing.T, s modules.Service, p *pod.Pod) error {
	t.Helper()
	b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	return (&SMTP{Image: "x.io/smtp-relay"}).Extend(s, p, b)
}

func service() modules.Service {
	return modules.Service{
		Name: "svc", Spiffe: true,
		CloudflareSTS: &modules.CloudflareSTS{URL: "https://sts.example", SPIFFEID: "spiffe://td/svc/svc"},
		Facets:        []modules.Facet{&workloadidentity.WorkloadIdentity{Impl: &spire.Identity{}}},
	}
}

func TestExtend(t *testing.T) {
	p := &pod.Pod{Name: "svc"}
	if err := extend(t, service(), p); err != nil {
		t.Fatal(err)
	}
	c := p.Container("svc-smtp")
	if c == nil {
		t.Fatal("no svc-smtp container")
	}
	if c.Image != "x.io/smtp-relay" || !slices.Contains(c.Environment, "BROKER_URL=https://sts.example") || !slices.Contains(c.Environment, "PROFILE=spiffe://td/svc/svc:email") {
		t.Errorf("relay = %+v", c)
	}
}

func TestExtendRefuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*modules.Service, *pod.Pod)
		want string
	}{{
		name: "without cloudflareSTS",
		edit: func(s *modules.Service, _ *pod.Pod) { s.CloudflareSTS = nil },
		want: "sets no cloudflareSTS",
	}, {
		name: "without workloadidentity",
		edit: func(s *modules.Service, _ *pod.Pod) { s.Spiffe = false },
		want: "sets no workloadidentity",
	}, {
		name: "a container named smtp",
		edit: func(_ *modules.Service, p *pod.Pod) { p.Add(&pod.Container{Name: "svc-smtp"}) },
		want: "container smtp has the name of the SMTP relay",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := service(), &pod.Pod{Name: "svc"}
			tc.edit(&s, p)
			if err := extend(t, s, p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
