package cli

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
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
		want: `journalctl --no-pager -n 100 _UID="$(id -u 'media')"`,
	}, {
		name: "follow since, with sudo",
		sudo: true,
		opts: logsOptions{lines: 10, follow: true, since: "-1h"},
		want: `sudo -n journalctl --no-pager -n 10 -f --since '-1h' _UID="$(id -u 'media')"`,
	}, {
		name: "one container",
		opts: logsOptions{lines: 20, container: "mtls-site"},
		want: `journalctl --no-pager -n 20 _UID="$(id -u 'media')" _SYSTEMD_USER_UNIT='media-mtls-site.service' + _UID="$(id -u 'media')" USER_UNIT='media-mtls-site.service'`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := logsCommand("media", tc.sudo, tc.opts); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestRemovalHosts(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"pi01":    {Services: []string{"media"}},
			"pi02":    {},
			"console": {},
		},
		Services: map[string]json.RawMessage{"media": nil},
	}
	for _, tc := range []struct {
		name string
		want []string
	}{
		{name: "media", want: []string{"console", "pi02"}},
		{name: "retired", want: []string{"console", "pi01", "pi02"}},
	} {
		got, err := removalHosts(s, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("removalHosts(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
	for _, name := range []string{"pi01", wire.ScopeHost} {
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
	if err := movedServices(map[string][]*wire.Status{
		"pi01": {{Scope: "site"}, {Scope: "media"}},
	}); err != nil {
		t.Errorf("never applied elsewhere: %v", err)
	}
	err := movedServices(map[string][]*wire.Status{
		"pi01": {{Scope: "site", Applied: applied}, {Scope: "media"}},
		"pi03": {{Scope: "site"}, {Scope: "media", Applied: applied}},
	})
	want := "site is on pi01: move it with hl move site; media is on pi03: move it with hl move media"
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
		args:      []string{"curl", "-sS", "http://site:8080/healthz"},
		want:      `systemd-run --user -M 'media@' --wait --pipe --quiet --collect /usr/bin/podman exec 'media-app' 'curl' '-sS' 'http://site:8080/healthz'`,
	}, {
		name:      "sidecar, with sudo, quoting",
		container: "mtls-site",
		sudo:      true,
		args:      []string{"sh", "-c", "echo 'hi' $HOME"},
		want:      `sudo -n systemd-run --user -M 'media@' --wait --pipe --quiet --collect /usr/bin/podman exec 'media-mtls-site' 'sh' '-c' 'echo '\''hi'\'' $HOME'`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := execCommand("media", tc.container, tc.sudo, tc.args); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestRestartCommand(t *testing.T) {
	got := restartCommand("media", []string{"mtls-site", "proxy"}, true)
	want := `sudo -n systemctl --user -M 'media@' restart 'media-mtls-site.service' 'media-proxy.service'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestChanges(t *testing.T) {
	failed := wire.Action{Unit: "spire-server.service", Verb: "start", Reason: "failed"}
	for _, tc := range []struct {
		name      string
		rep       wire.Report
		all, file bool
	}{
		{name: "none"},
		{name: "file", rep: wire.Report{Changes: []wire.Change{{Kind: wire.Update, Path: "/etc/hosts"}}}, all: true, file: true},
		{name: "package", rep: wire.Report{Changes: []wire.Change{{Kind: wire.Create, Path: "package vlan"}}}, all: true, file: true},
		// A unit failed waiting for a service being moved, e.g. the SPIRE
		// server, doesn't keep hl service move from readying the new host.
		{name: "failed unit", rep: wire.Report{Actions: []wire.Action{failed}}, all: true},
	} {
		if got := changes(&tc.rep); got != tc.all {
			t.Errorf("%s: changes = %v, want %v", tc.name, got, tc.all)
		}
		if got := fileChanges(&tc.rep); got != tc.file {
			t.Errorf("%s: fileChanges = %v, want %v", tc.name, got, tc.file)
		}
	}
}
