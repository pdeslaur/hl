//go:build !windows

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/wire"
)

// A service user can also plant a FIFO where the agent, running as root,
// reads a file. Opening it blocks while nothing writes to it, and reading it
// blocks while a writer holds it open: neither may hang the agent.

func TestFIFOAtFile(t *testing.T) {
	for _, writer := range []bool{false, true} {
		t.Run(fmt.Sprintf("writer=%t", writer), func(t *testing.T) {
			fx := newFixture(t)
			fifo := filepath.Join(fx.root, "home/svc/.config/app.conf")
			if err := os.MkdirAll(filepath.Dir(fifo), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(fifo, 0o644); err != nil {
				t.Fatal(err)
			}
			if writer {
				// O_RDWR opens a FIFO without waiting for a reader.
				w, err := os.OpenFile(fifo, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				if _, err := w.WriteString("planted\n"); err != nil {
					t.Fatal(err)
				}
			}

			// A regression blocks forever, so bound the dry run.
			s := symlinkSpec()
			var rep *wire.Report
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				rep, err = fx.reconcile(s.resolved(), s.blobs(), true)
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("dry run blocked on a FIFO")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range rep.Changes {
				if len(c.Old) > 0 {
					t.Errorf("%s %s: old contents %q", c.Kind, c.Path, c.Old)
				}
			}

			// Applying replaces the FIFO.
			fx.apply(s, false)
			if fi, err := os.Lstat(fifo); err != nil {
				t.Fatal(err)
			} else if !fi.Mode().IsRegular() {
				t.Fatalf("app.conf is %v, not a regular file", fi.Mode())
			}
			assertEqual(t, "app.conf", fx.read("/home/svc/.config/app.conf"), "from hl\n")
		})
	}
}
