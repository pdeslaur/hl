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
