//go:build unix

package hlet

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStartUnit runs StartUnit against a systemctl whose start exits with a
// status, and whose show prints the unit's result.
func TestStartUnit(t *testing.T) {
	const busy = "Result=exit-code\nExecMainStatus=76"
	for _, tc := range []struct {
		name, exit, show string
		busy             bool
		want             string // in the error; "" for none
	}{
		{name: "done", exit: "0", show: busy},
		{name: "failed", exit: "1", show: "Result=exit-code\nExecMainStatus=1", want: "Job failed"},
		{name: "busy", exit: "1", show: busy, busy: true, want: "try again"},
		{name: "timed out", exit: "1", show: "Result=timeout\nExecMainStatus=76", want: "Job failed"},
		{name: "refused by polkit, after a busy run", exit: "4", show: busy, want: "Job failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			script := `#!/bin/sh
echo "$@" >>` + dir + `/calls
case $1 in
start) echo "Job failed" >&2; exit ` + tc.exit + ` ;;
show) echo "` + tc.show + `" ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

			err := StartUnit(t.Context(), "hl-restart@radarr.service")
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("StartUnit = %v, want %q", err, tc.want)
			}
			if errors.Is(err, ErrBusy) != tc.busy {
				t.Errorf("StartUnit = %v, busy want %t", err, tc.busy)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if want := "start --no-ask-password hl-restart@radarr.service\n"; !strings.HasPrefix(string(calls), want) {
				t.Errorf("systemctl ran with %s, want %s first", calls, want)
			}
		})
	}
}
