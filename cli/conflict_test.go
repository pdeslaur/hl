package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

// TestCommandsRefuseConflict runs the commands that plan or apply on a spec
// where a service not named shares its AppArmor profile with whoami. Each must
// fail on the conflict, before connecting to the host, which doesn't exist.
func TestCommandsRefuseConflict(t *testing.T) {
	lab, err := os.ReadFile(filepath.Join("..", "examples", "01-one-service", "lab.cue"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	conflict := `package lab

services: {
	whoami: {
		apparmor: {profile: "app", local: "deny /a r,"}
		containers: app: volumes: "/data": "data"
		backup: restic: {
			repository: "/backups"
			password: op: "op://Lab/Restic/password"
		}
	}
	other: {
		host: "pi"
		uid:  2002
		apparmor: {profile: "app", local: "deny /b r,"}
		containers: app: image: "docker.io/traefik/whoami:v1"
	}
}
`
	for name, data := range map[string]string{"lab.cue": string(lab), "conflict.cue": conflict} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const want = "host pi: /etc/apparmor.d/local/app is added by both other and whoami"
	cfg := &config{Spec: dir, Cache: t.TempDir()}
	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
		args []string
	}{
		{"check", checkCmd(cfg), []string{}},
		{"plan", planCmd(cfg), []string{"whoami"}},
		{"apply", applyCmd(cfg), []string{"--yes", "whoami"}},
		{"host plan", hostPlanCmd(cfg), []string{"pi"}},
		{"host apply", hostApplyCmd(cfg), []string{"--yes", "pi"}},
		{"move", moveCmd(cfg), []string{"whoami", "--old-host-gone", "--discard-data"}},
		{"restore", restoreCmd(cfg), []string{"whoami"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cmd.SetArgs(tt.args)
			tt.cmd.SetOut(io.Discard)
			tt.cmd.SetErr(io.Discard)
			if err := tt.cmd.ExecuteContext(t.Context()); err == nil || err.Error() != want {
				t.Errorf("error = %v, want %s", err, want)
			}
		})
	}
}

func TestResolveWorkloadsRefusesConflict(t *testing.T) {
	// Both render /tmp/same.
	s := &spec.Spec{
		Hosts: map[string]spec.Host{"h": {Platform: bundle.Platform{Init: bundle.Systemd}, Workloads: []string{"a", "b"}}},
		Workloads: map[string]json.RawMessage{
			"a": json.RawMessage(`{"module":"clitest.agent","name":"same","host":"h"}`),
			"b": json.RawMessage(`{"module":"clitest.other","name":"same","host":"h"}`),
		},
	}
	k := modules.WorkloadKind{Command: "agent", Module: "clitest.agent"}
	if _, err := resolveWorkloads(s, k, []string{"a"}); err == nil || !strings.Contains(err.Error(), "/tmp/same is added by both a and b") {
		t.Errorf("error = %v, want the conflict", err)
	}
}
