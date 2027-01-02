package moduletest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/modules"
)

// recorder is a testing.TB keeping the errors a check reports.
type recorder struct {
	testing.TB
	errors []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

// spiffeMod is the Go type of the definition #Mod that TestCheckSPIFFE writes,
// whose options say whether it asks for the SPIRE agent and exports SPIFFE IDs.
type spiffeMod struct {
	Export bool `json:"export"`
	Need   bool `json:"need"`
}

func (m *spiffeMod) Needs() modules.Needs {
	return modules.Needs{SPIFFE: m.Need}
}

// TestCheckSPIFFE checks that a module is reported when it exports SPIFFE IDs
// without asking for the agent, or asks without exporting any, and only then.
func TestCheckSPIFFE(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"cue.mod/module.cue": `module: "example.com/test"
language: version: "v0.9.0"
`,
		"mod.cue": `package test

#Mod: {
	export: bool
	need:   bool
	if export {
		#exports: spiffe: workloads: app: "app.service"
	}
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	def := Definition(t, dir, "#Mod")

	for _, tt := range []struct {
		name    string
		options string
		m       any
		want    string // in the one error reported, or "" for none
	}{
		{"neither", `{"export": false, "need": false}`, new(spiffeMod), ""},
		{"both", `{"export": true, "need": true}`, new(spiffeMod), ""},
		{"exports only", `{"export": true, "need": false}`, new(spiffeMod), "asks for the SPIRE agent false, but exports SPIFFE IDs true"},
		{"asks only", `{"export": false, "need": true}`, new(spiffeMod), "asks for the SPIRE agent true, but exports SPIFFE IDs false"},
		// A map isn't a modules.Requester, so it can't ask for anything.
		{"exports, can't ask", `{"export": true, "need": false}`, &map[string]any{}, "asks for the SPIRE agent false, but exports SPIFFE IDs true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &recorder{TB: t}
			CheckSPIFFE(r, def, tt.options, tt.m)
			if tt.want == "" {
				if len(r.errors) != 0 {
					t.Errorf("errors = %q, want none", r.errors)
				}
				return
			}
			if len(r.errors) != 1 || !strings.Contains(r.errors[0], tt.want) {
				t.Errorf("errors = %q, want one containing %q", r.errors, tt.want)
			}
		})
	}
}
