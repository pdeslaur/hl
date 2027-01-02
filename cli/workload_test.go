package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

type cliTestWorkload struct {
	Name string `json:"name"`
	Host string `json:"host"`
}

func (w *cliTestWorkload) Render(_ modules.Host, b *modules.Builder) error {
	b.File(bundle.File{Path: "/tmp/" + w.Name, Owner: modules.RootOwner, Mode: 0o644})
	return nil
}

// warningWorkload has a warning, and a secret that no environment sets.
type warningWorkload struct{ cliTestWorkload }

func (w *warningWorkload) Render(_ modules.Host, b *modules.Builder) error {
	b.File(bundle.File{
		Path:  "/etc/" + w.Name,
		Owner: modules.RootOwner,
		Mode:  0o600,
		Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "env", Ref: "HL_TEST_UNSET_TOKEN"}}},
	})
	return nil
}

func (w *warningWorkload) Warnings(modules.Host) ([]string, error) {
	return []string{w.Name + " is likely a mistake"}, nil
}

func init() {
	modules.Register("clitest.agent", func() any { return new(cliTestWorkload) })
	modules.Register("clitest.other", func() any { return new(cliTestWorkload) })
	modules.Register("clitest.warning", func() any { return new(warningWorkload) })
}

func TestWorkloadFilteringAndResolution(t *testing.T) {
	k := modules.WorkloadKind{Command: "agent", Module: "clitest.agent", Short: "Manage agents"}
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"mini01": {
				Platform:  bundle.Platform{Arch: "amd64", StateDir: "/var/lib/hl", Init: bundle.Systemd, Packages: bundle.Apt},
				Services:  []string{"jellyfin"},
				Workloads: []string{"issue-worker", "other"},
			},
			"rasp01": {
				Platform: bundle.Platform{Arch: "arm64", StateDir: "/var/lib/hl", Init: bundle.Systemd},
			},
		},
		Services: map[string]json.RawMessage{
			"jellyfin": json.RawMessage(`{"module":"service","name":"jellyfin","host":"mini01"}`),
		},
		Workloads: map[string]json.RawMessage{
			"issue-worker": json.RawMessage(`{"module":"clitest.agent","name":"issue-worker","host":"mini01"}`),
			"other":        json.RawMessage(`{"module":"clitest.other","name":"other","host":"mini01"}`),
		},
	}

	names, err := workloadNamesFor(s, k.Module)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"issue-worker"}) {
		t.Errorf("workloadNamesFor = %v, want [issue-worker]", names)
	}

	targets, err := resolveWorkloads(s, k, names)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets["mini01"]) != 1 || targets["mini01"][0].Scope != "issue-worker" {
		t.Errorf("targets = %+v", targets)
	}

	for _, tc := range []struct {
		name string
		want string
	}{
		{"mini01", "is a host"},
		{"jellyfin", "is a service"},
		{"other", "clitest.other"},
		{"missing", "is not a agent workload"},
	} {
		if err := checkWorkloadKind(s, k, tc.name); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("checkWorkloadKind(%q) = %v, want %q", tc.name, err, tc.want)
		}
	}

	hosts, err := candidateWorkloadHosts(s, k, "issue-worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(hosts, []string{"rasp01"}) {
		t.Errorf("candidateWorkloadHosts = %v, want [rasp01]", hosts)
	}

	hosts, err = candidateWorkloadHosts(s, k, "issue-worker", []string{"rasp01"})
	if err != nil || !slices.Equal(hosts, []string{"rasp01"}) {
		t.Errorf("--from rasp01 = %v, %v; want [rasp01]", hosts, err)
	}
	for from, want := range map[string]string{
		"mini01": "--from mini01 is the host the spec places issue-worker on",
		"nope":   `--from: no host "nope" (hosts: [mini01 rasp01])`,
	} {
		if _, err := candidateWorkloadHosts(s, k, "issue-worker", []string{from}); err == nil || err.Error() != want {
			t.Errorf("--from %s: err = %v, want %q", from, err, want)
		}
	}

	cmd := workloadCmd(&config{}, k)
	var subs []string
	for _, c := range cmd.Commands() {
		subs = append(subs, c.Name())
	}
	slices.Sort(subs)
	if !slices.Equal(subs, []string{"apply", "plan", "remove", "status"}) {
		t.Errorf("subcommands = %v, want [apply plan remove status]", subs)
	}
}

func TestWorkloadModuleCommands(t *testing.T) {
	k := modules.WorkloadKind{
		Command: "agent",
		Module:  "clitest.agent",
		Commands: func() []*cobra.Command {
			return []*cobra.Command{{Use: "run <name>", Run: func(*cobra.Command, []string) {}}}
		},
	}
	cmd := workloadCmd(&config{}, k)
	for _, name := range []string{"apply", "plan", "remove", "run", "status"} {
		if got, _, err := cmd.Find([]string{name}); err != nil || got.Name() != name {
			t.Errorf("Find(%q) = %v, %v", name, got.Name(), err)
		}
	}
}

// TestWorkloadCommandsPrintWarnings runs the commands on a workload with a
// warning. They then fail to resolve a secret, before connecting to the host.
func TestWorkloadCommandsPrintWarnings(t *testing.T) {
	lab, err := os.ReadFile(filepath.Join("..", "examples", "01-one-service", "lab.cue"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const worker = `package lab

workloads: worker: {
	module: "clitest.warning"
	host:   "pi"
}
`
	for name, data := range map[string]string{"lab.cue": string(lab), "worker.cue": worker} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// apply without --yes wants a terminal, which the null device passes for.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	stdin := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = stdin }()

	const want = "warning: worker is likely a mistake\n"
	const wantErr = "HL_TEST_UNSET_TOKEN"
	cfg := &config{Spec: dir, Cache: t.TempDir()}
	k := modules.WorkloadKind{Command: "agent", Module: "clitest.warning"}
	for _, args := range [][]string{
		{"plan", "worker"},
		{"apply", "worker"},
		{"apply", "--yes", "worker"},
		{"apply", "--yes"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out bytes.Buffer
			cmd := workloadCmd(cfg, k)
			cmd.SetArgs(args)
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), wantErr) {
				t.Errorf("error = %v, want %q", err, wantErr)
			}
			if strings.Count(out.String(), want) != 1 {
				t.Errorf("output = %q, want %q in it once", out.String(), want)
			}
		})
	}
}
