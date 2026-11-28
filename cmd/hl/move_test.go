package main

import (
	"slices"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/spec"
)

func TestOtherServiceHosts(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"pi01":    {Services: []string{"media"}},
			"pi02":    {Services: []string{"site"}},
			"vps":     {},
			"console": {},
		},
	}
	for _, tc := range []struct {
		host string
		want []string
	}{
		{host: "pi01", want: []string{"pi02"}},
		{host: "pi02", want: []string{"pi01"}},
		{host: "vps", want: []string{"pi01", "pi02"}},
	} {
		if got := otherServiceHosts(s, tc.host); !slices.Equal(got, tc.want) {
			t.Errorf("otherServiceHosts(%s) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
