package moduletest

import (
	"fmt"
	"strings"
	"testing"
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

// TestCheckSPIFFEReportsDisagreement checks that a module exporting a SPIFFE
// unit without asking for the agent is reported: restic's options with an
// offsite copy, decoded into a type that asks for nothing.
func TestCheckSPIFFEReportsDisagreement(t *testing.T) {
	def := Definition(t, "../backup/restic", "#Restic")
	options := `{"repository": "/srv", "password": {"env": "P"}, "offsite": {"bucket": "lab-backups", "audience": "//iam.googleapis.com/x"}}`
	r := &recorder{TB: t}
	CheckSPIFFE(r, def, options, &map[string]any{})
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "asks for the SPIRE agent false, but exports SPIFFE IDs true") {
		t.Errorf("errors = %q, want the disagreement reported", r.errors)
	}
}
