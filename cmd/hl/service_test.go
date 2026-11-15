package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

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
	}, {
		name: "one container",
		opts: logsOptions{lines: 20, container: "mtls-radarr"},
		want: `journalctl --no-pager -n 20 _UID="$(id -u 'gatus')" _SYSTEMD_USER_UNIT='gatus-mtls-radarr.service' + _UID="$(id -u 'gatus')" USER_UNIT='gatus-mtls-radarr.service'`,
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

func TestSnapshotRE(t *testing.T) {
	for s, want := range map[string]bool{
		"latest":   true,
		"4f2a9c1e": true,
		"4f2a9c1e0b7d3a5f6e8c9d0a1b2c3d4e5f60718293a4b5c6d7e8f9a0b1c2d3e4": true,
		"4f2a9c1":          false, // too short
		"latest:/home/svc": false,
		"4F2A9C1E":         false,
		"../../etc":        false,
		"latest --delete":  false,
	} {
		if got := snapshotRE.MatchString(s); got != want {
			t.Errorf("snapshotRE.MatchString(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestMovedServices(t *testing.T) {
	applied := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := movedServices(map[string][]*bundle.Status{
		"rasp01": {{Scope: "wealthfolio"}, {Scope: "gatus"}},
	}); err != nil {
		t.Errorf("never applied elsewhere: %v", err)
	}
	err := movedServices(map[string][]*bundle.Status{
		"rasp01": {{Scope: "wealthfolio", Applied: applied}, {Scope: "gatus"}},
		"rasp00": {{Scope: "wealthfolio"}, {Scope: "gatus", Applied: applied}},
	})
	want := "gatus is on rasp00: move it with hl service move gatus; wealthfolio is on rasp01: move it with hl service move wealthfolio"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}

func TestExecCommand(t *testing.T) {
	for _, tc := range []struct {
		name      string
		container string
		sudo      bool
		args      []string
		want      string
	}{{
		name:      "app",
		container: "app",
		args:      []string{"curl", "-sS", "http://radarr:7878/ping"},
		want:      `systemd-run --user -M 'prowlarr@' --wait --pipe --quiet --collect /usr/bin/podman exec 'prowlarr-app' 'curl' '-sS' 'http://radarr:7878/ping'`,
	}, {
		name:      "sidecar, with sudo, quoting",
		container: "mtls-radarr",
		sudo:      true,
		args:      []string{"sh", "-c", "echo 'hi' $HOME"},
		want:      `sudo -n systemd-run --user -M 'prowlarr@' --wait --pipe --quiet --collect /usr/bin/podman exec 'prowlarr-mtls-radarr' 'sh' '-c' 'echo '\''hi'\'' $HOME'`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := execCommand("prowlarr", tc.container, tc.sudo, tc.args); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestRestartCommand(t *testing.T) {
	got := restartCommand("radarr", []string{"mtls-nzbget1", "mtls-nzbget2"}, true)
	want := `sudo -n systemctl --user -M 'radarr@' restart 'radarr-mtls-nzbget1.service' 'radarr-mtls-nzbget2.service'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
