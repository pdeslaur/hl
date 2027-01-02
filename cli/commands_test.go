package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/secrets"
)

// countingResolver resolves every reference to its own name, counting calls.
type countingResolver struct{ calls *int }

func (c countingResolver) ResolveAll(_ context.Context, refs []string) (map[string]string, error) {
	*c.calls++
	out := map[string]string{}
	for _, r := range refs {
		out[r] = r
	}
	return out, nil
}

func TestMaterializeByHost(t *testing.T) {
	var calls int
	d := &deploy.Deployer{Secrets: secrets.Providers{"op": countingResolver{&calls}}}
	withSecret := func(host, scope string) *bundle.Bundle {
		return &bundle.Bundle{Host: host, Scope: scope, Files: []bundle.File{{
			Path:  "/etc/" + scope,
			Owner: "root",
			Mode:  0o600,
			Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "op", Ref: "op://Lab/Secrets/" + host}}},
		}}}
	}
	targets := map[string][]*bundle.Bundle{
		"pi01": {withSecret("pi01", "a"), withSecret("pi01", "b")},
		"pi02": {withSecret("pi02", "c")},
	}

	byHost, err := materializeByHost(context.Background(), d, []string{"pi01", "pi02"}, targets)
	if err != nil {
		t.Fatal(err)
	}
	// One call for every host, so 1Password asks for approval once.
	if calls != 1 {
		t.Errorf("resolved secrets with %d calls, want 1", calls)
	}
	for h, bs := range targets {
		ms := byHost[h]
		if len(ms) != len(bs) {
			t.Fatalf("%s has %d bundles, want %d", h, len(ms), len(bs))
		}
		for i, m := range ms {
			if m.Resolved.Host != h || m.Resolved.Scope != bs[i].Scope {
				t.Errorf("%s's bundle %d is %s on %s, want %s", h, i, m.Resolved.Scope, m.Resolved.Host, bs[i].Scope)
			}
		}
	}
}

// TestCommandsPrintWarnings runs the commands on a service with a warning of
// each kind. plan and apply then fail to resolve a secret, before connecting
// to the host, which doesn't exist.
func TestCommandsPrintWarnings(t *testing.T) {
	lab, err := os.ReadFile(filepath.Join("..", "examples", "01-one-service", "lab.cue"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const exposed = `package lab

services: whoami: {
	mesh: {
		port: 8080
		tailscale: authKey: env: "HL_TEST_UNSET_AUTHKEY"
	}
	containers: db: image: "docker.io/library/redis:8"
}
`
	for name, data := range map[string]string{"lab.cue": string(lab), "exposed.cue": exposed} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const want = "warning: service whoami: no backup holds volumes [tailscale]; set backup, or backup: false\n" +
		"warning: service whoami: mesh.tailscale exposes every localhost port of the pod to the tailnet, " +
		"including those of containers [app db]; limit the node to tcp:443 in your tailnet policy\n"
	cfg := &config{Spec: dir, Cache: t.TempDir()}
	for _, tt := range []struct {
		name    string
		cmd     *cobra.Command
		args    []string
		wantErr string
	}{
		{"check", checkCmd(cfg), []string{}, ""},
		{"plan", planCmd(cfg), []string{"whoami"}, "HL_TEST_UNSET_AUTHKEY"},
		{"apply", applyCmd(cfg), []string{"--yes", "whoami"}, "HL_TEST_UNSET_AUTHKEY"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			tt.cmd.SetArgs(tt.args)
			tt.cmd.SetOut(&out)
			tt.cmd.SetErr(io.Discard)
			err := tt.cmd.ExecuteContext(t.Context())
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			if strings.Count(out.String(), want) != 1 {
				t.Errorf("output = %q, want %q in it once", out.String(), want)
			}
		})
	}
}

// TestServiceCommandsRefuseOtherNames runs service commands with a host's name,
// which must point to the host's command, and with a name the spec lacks. Each
// must fail before connecting to the host, which doesn't exist.
func TestServiceCommandsRefuseOtherNames(t *testing.T) {
	cfg := &config{Spec: filepath.Join("..", "examples", "01-one-service"), Cache: t.TempDir()}
	for _, tt := range []struct {
		name string
		cmd  func(*config) *cobra.Command
		args []string
	}{
		{"plan", planCmd, nil},
		{"apply", applyCmd, []string{"--yes"}},
		{"status", statusCmd, nil},
	} {
		for arg, want := range map[string]string{
			"pi":   `"pi" is a host: use hl host ` + tt.name,
			"nope": `"nope" is not a service in the spec`,
		} {
			t.Run(tt.name+" "+arg, func(t *testing.T) {
				cmd := tt.cmd(cfg)
				cmd.SetArgs(append([]string{arg}, tt.args...))
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				if err := cmd.ExecuteContext(t.Context()); err == nil || err.Error() != want {
					t.Errorf("error = %v, want %s", err, want)
				}
			})
		}
	}
}
