package compile

import (
	"encoding/json"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

type testWorkload struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Warn string `json:"warn,omitempty"`
}

func (w *testWorkload) Render(_ modules.Host, b *modules.Builder) error {
	b.File(bundle.File{
		Path:  "/etc/workloads/" + w.Name + ".json",
		Owner: modules.RootOwner,
		Mode:  0o644,
		Parts: []bundle.Part{bundle.Text(w.Name)},
	})
	return nil
}

func (w *testWorkload) Warnings(_ modules.Host) ([]string, error) {
	if w.Warn == "" {
		return nil, nil
	}
	return []string{w.Warn}, nil
}

func init() {
	modules.Register("compiletest.workload", func() any { return new(testWorkload) })
}

func TestWorkloadCompileAndWarnings(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"mini01": {
				Platform:  bundle.Platform{Arch: "amd64", StateDir: "/var/lib/hl", Init: bundle.Systemd, LSM: bundle.SELinux},
				Workloads: []string{"worker"},
			},
		},
		Workloads: map[string]json.RawMessage{
			"worker": json.RawMessage(`{"module":"compiletest.workload","name":"worker","host":"mini01","warn":"check config"}`),
		},
	}

	b, err := Workload(s, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if b.Host != "mini01" || b.Scope != "worker" {
		t.Errorf("bundle = %s/%s, want mini01/worker", b.Host, b.Scope)
	}
	if len(b.Files) != 1 || b.Files[0].Path != "/etc/workloads/worker.json" {
		t.Errorf("files = %+v", b.Files)
	}
	if got := WorkloadHostOf(s, "worker"); got != "mini01" {
		t.Errorf("WorkloadHostOf = %q, want mini01", got)
	}

	ws, err := WorkloadWarnings(s, []string{"worker"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0] != "check config" {
		t.Errorf("warnings = %v, want [check config]", ws)
	}
}

func TestScopedErrors(t *testing.T) {
	// Undecodable, so the errors also show that decoding comes last.
	bad := json.RawMessage(`{"module":"compiletest.missing"}`)
	_, decodeErr := modules.Decode(bad)
	if decodeErr == nil {
		t.Fatal("decoded an unregistered module")
	}
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"mini01": {
				Services:  []string{"bad", "unlisted"},
				Workloads: []string{"bad", "unlisted"},
			},
		},
		Services:  map[string]json.RawMessage{"bad": bad, "idle": bad},
		Workloads: map[string]json.RawMessage{"bad": bad, "idle": bad},
	}

	service := func(name string) error { _, err := Service(s, name); return err }
	serviceWarnings := func(name string) error { _, err := Warnings(s, []string{name}); return err }
	workload := func(name string) error { _, err := Workload(s, name); return err }
	workloadWarnings := func(name string) error { _, err := WorkloadWarnings(s, []string{name}); return err }

	for _, tt := range []struct {
		name              string
		compile, warnings func(string) error
		arg, want         string
	}{
		{"service missing from the spec", service, serviceWarnings, "unlisted", `no service "unlisted" in the spec`},
		{"service on no host", service, serviceWarnings, "idle", "service idle is not enabled on any host"},
		{"undecodable service", service, serviceWarnings, "bad", "service bad: " + decodeErr.Error()},
		{"workload missing from the spec", workload, workloadWarnings, "unlisted", `no workload "unlisted" in the spec`},
		{"workload on no host", workload, workloadWarnings, "idle", "workload idle is not placed on any host"},
		{"undecodable workload", workload, workloadWarnings, "bad", "workload bad: " + decodeErr.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.compile(tt.arg); err == nil || err.Error() != tt.want {
				t.Errorf("compile error = %v, want %s", err, tt.want)
			}
			if err := tt.warnings(tt.arg); err == nil || err.Error() != tt.want {
				t.Errorf("warnings error = %v, want %s", err, tt.want)
			}
		})
	}
}
