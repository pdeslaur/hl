package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
)

func TestLogsCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		sudo bool
		opts logsOptions
		want string
	}{{
		name: "recent",
		opts: logsOptions{lines: 100},
		want: `journalctl --no-pager -n 100 _UID="$(id -u 'gatus')"`,
	}, {
		name: "follow since, with sudo",
		sudo: true,
		opts: logsOptions{lines: 10, follow: true, since: "-1h"},
		want: `sudo -n journalctl --no-pager -n 10 -f --since '-1h' _UID="$(id -u 'gatus')"`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := logsCommand("gatus", tc.sudo, tc.opts); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestRemovalHosts(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"rasp01": {Services: []string{"gatus"}},
			"rasp02": {},
			"kvm01":  {},
		},
		Services: map[string]json.RawMessage{"gatus": nil},
	}
	for _, tc := range []struct {
		name string
		want []string
	}{
		{name: "gatus", want: []string{"kvm01", "rasp02"}},
		{name: "retired", want: []string{"kvm01", "rasp01", "rasp02"}},
	} {
		got, err := removalHosts(s, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("removalHosts(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
	for _, name := range []string{"rasp01", bundle.ScopeHost} {
		if _, err := removalHosts(s, name); err == nil {
			t.Errorf("removalHosts(%q) succeeded", name)
		}
	}
}
