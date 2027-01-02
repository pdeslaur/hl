package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/modules"
)

// fakeRun records which hosts were planned and applied, and whether the
// prompt was shown.
type fakeRun struct {
	changed map[string]bool
	planErr error
	answer  bool

	mu      sync.Mutex
	planned []string
	applied []string
	asked   bool
}

func (f *fakeRun) plan(h string, out io.Writer) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.planned = append(f.planned, h)
	io.WriteString(out, "plan "+h+"\n")
	return f.changed[h], f.planErr
}

func (f *fakeRun) apply(h string, out io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, h)
	return nil
}

func (f *fakeRun) ask() bool {
	f.asked = true
	return f.answer
}

func (f *fakeRun) run(t *testing.T, yes bool) (string, error) {
	t.Helper()
	var w bytes.Buffer
	err := planAndApply(context.Background(), &w, []string{"pi01", "pi02"}, yes, f.ask, f.plan, f.apply)
	slices.Sort(f.planned)
	slices.Sort(f.applied)
	return w.String(), err
}

func TestPlanAndApplyAccepted(t *testing.T) {
	f := &fakeRun{changed: map[string]bool{"pi02": true}, answer: true}
	if _, err := f.run(t, false); err != nil {
		t.Fatal(err)
	}
	if !f.asked {
		t.Error("not asked")
	}
	// Every host is applied, not only those changing: it's what the plan
	// showed, and applying an unchanged host does nothing.
	if want := []string{"pi01", "pi02"}; !slices.Equal(f.planned, want) || !slices.Equal(f.applied, want) {
		t.Errorf("planned %v, applied %v, want %v both", f.planned, f.applied, want)
	}
}

func TestPlanAndApplyDeclined(t *testing.T) {
	f := &fakeRun{changed: map[string]bool{"pi01": true}, answer: false}
	out, err := f.run(t, false)
	if err != nil {
		t.Fatal(err)
	}
	if !f.asked || len(f.applied) != 0 {
		t.Errorf("asked %v, applied %v, want asked and nothing applied", f.asked, f.applied)
	}
	if !strings.Contains(out, "Not applied.") {
		t.Errorf("output %q doesn't say it wasn't applied", out)
	}
}

func TestPlanAndApplyNoChanges(t *testing.T) {
	f := &fakeRun{answer: true}
	out, err := f.run(t, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.asked || len(f.applied) != 0 {
		t.Errorf("asked %v, applied %v, want neither", f.asked, f.applied)
	}
	if !strings.Contains(out, "No changes.") {
		t.Errorf("output %q doesn't say there are no changes", out)
	}
}

func TestPlanAndApplyPlanFailed(t *testing.T) {
	f := &fakeRun{changed: map[string]bool{"pi01": true}, planErr: errors.New("boom"), answer: true}
	if _, err := f.run(t, false); err == nil {
		t.Fatal("planAndApply succeeded, want the plan's error")
	}
	if f.asked || len(f.applied) != 0 {
		t.Errorf("asked %v, applied %v, want neither", f.asked, f.applied)
	}
}

func TestPlanAndApplyYes(t *testing.T) {
	f := &fakeRun{}
	if _, err := f.run(t, true); err != nil {
		t.Fatal(err)
	}
	if f.asked || len(f.planned) != 0 {
		t.Errorf("asked %v, planned %v, want neither", f.asked, f.planned)
	}
	if want := []string{"pi01", "pi02"}; !slices.Equal(f.applied, want) {
		t.Errorf("applied %v, want %v", f.applied, want)
	}
}

// TestApplyRefusesWithoutTerminal runs each apply without --yes and with a pipe
// as stdin. The spec's folder is empty, so an apply that loads the spec before
// refusing fails with another error.
func TestApplyRefusesWithoutTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	stdin := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = stdin
		r.Close()
	})

	cfg := &config{Spec: t.TempDir(), Cache: t.TempDir()}
	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
	}{
		{"apply", applyCmd(cfg)},
		{"host apply", hostApplyCmd(cfg)},
		{"workload apply", workloadApplyCmd(cfg, modules.WorkloadKind{Command: "agent"})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cmd.SetArgs([]string{})
			tt.cmd.SetOut(io.Discard)
			tt.cmd.SetErr(io.Discard)
			if err := tt.cmd.ExecuteContext(t.Context()); !errors.Is(err, errNoTerminal) {
				t.Errorf("error = %v, want %v", err, errNoTerminal)
			}
		})
	}
}
