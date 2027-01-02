//go:build !windows

package command

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

// A held lock has a status of its own.
func TestHeldLockExitStatus(t *testing.T) {
	root, log := newScopeHost(t)
	f, err := os.Create(filepath.Join(root, "state", "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range [][]string{{"restart"}, {"stop"}, {"restart", "--container", "svc-app"}} {
		err := Run(t.Context(), append(cmd, "--state", "/state", "--root", root, "--scope", "svc"), strings.NewReader(""), io.Discard)
		if got := ExitStatus(err); got != bundle.ExitLocked {
			t.Errorf("%s: %v, status %d, want %d", cmd, err, got, bundle.ExitLocked)
		}
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("the unit ran without the lock")
	}
}
