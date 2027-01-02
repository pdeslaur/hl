package cli

import (
	"encoding/json"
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

func init() {
	modules.Register("clitest.agent", func() any { return new(cliTestWorkload) })
	modules.Register("clitest.other", func() any { return new(cliTestWorkload) })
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
