package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent"
	"github.com/pdeslaur/hl/internal/wire"
)

// Every command that takes a JSON request refuses an empty or malformed one.
func TestRunRefusesBadRequests(t *testing.T) {
	for cmd, what := range map[string]string{
		"manifest":    "paths",
		"status":      "scopes",
		"restart":     "scopes",
		"stop":        "scopes",
		"run-stopped": "the unit to run",
		"devid":       "the DevID request",
	} {
		for _, tc := range []struct{ name, in, want string }{
			{"empty", "", "EOF"},
			{"malformed", "x", "invalid character 'x' looking for beginning of value"},
		} {
			t.Run(cmd+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				var out bytes.Buffer
				err := Run(t.Context(), []string{cmd, "--state", dir, "--root", dir}, strings.NewReader(tc.in), &out)
				if want := "decoding " + what + ": " + tc.want; err == nil || err.Error() != want {
					t.Errorf("Run: %v, want %q", err, want)
				}
				if out.Len() != 0 {
					t.Errorf("printed %q", &out)
				}
			})
		}
	}
}

var errUnit = errors.New("unit failed")

// failingDriver fails every unit.
type failingDriver struct{}

func (failingDriver) Run(context.Context, bundle.Unit, string) error { return errUnit }
func (failingDriver) Reload(context.Context, bundle.Manager) error   { return nil }
func (failingDriver) Status(context.Context, bundle.Manager, []string) ([]wire.UnitStatus, error) {
	return nil, nil
}

// noSystem has no users or packages, and does nothing.
type noSystem struct{}

func (noSystem) LookupUser(string) (uid, gid int, ok bool, err error) { return 0, 0, false, nil }
func (noSystem) Run(context.Context, string, ...string) error         { return nil }
func (noSystem) Command(context.Context, io.Reader, string, ...string) ([]byte, error) {
	return nil, nil
}

// applyBundle applies one bundle to an empty host, and returns what it printed.
func applyBundle(t *testing.T, res *wire.Resolved) (string, error) {
	t.Helper()
	a := &agent.Agent{
		Root:     t.TempDir(),
		StateDir: "/state",
		Drivers:  map[bundle.Init]agent.Driver{bundle.InitD: failingDriver{}},
		System:   noSystem{},
	}
	var in, out bytes.Buffer
	if err := wire.WriteApply(&in, []*wire.Resolved{res}, nil); err != nil {
		t.Fatal(err)
	}
	err := apply(t.Context(), a, &in, &out, false)
	return out.String(), err
}

func TestFailedApplyPrintsReports(t *testing.T) {
	out, err := applyBundle(t, &wire.Resolved{
		Scope: "svc",
		Units: []bundle.Unit{{Manager: bundle.Manager{Init: bundle.InitD}, Name: "S50svc"}},
	})
	if !errors.Is(err, errUnit) {
		t.Errorf("apply: %v, want %v", err, errUnit)
	}
	var reps []*wire.Report
	if err := json.Unmarshal([]byte(out), &reps); err != nil {
		t.Fatalf("decoding the reports %q: %v", out, err)
	}
	if len(reps) != 1 || reps[0].Scope != "svc" {
		t.Errorf("printed %s, want one report for svc", out)
	}
}

// main exits with bundle.ExitReboot only if it finds agent.ErrReboot.
func TestApplyReturnsErrReboot(t *testing.T) {
	_, err := applyBundle(t, &wire.Resolved{
		Scope:    "svc",
		Platform: bundle.Platform{Packages: bundle.Transactional},
		Packages: []string{"restic"},
	})
	if !errors.Is(err, agent.ErrReboot) {
		t.Errorf("apply: %v, want %v", err, agent.ErrReboot)
	}
}
