//go:build !windows

package hlet

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pdeslaur/hl/internal/wire"
)

// promptly fails the test if f, which a FIFO could block forever, doesn't
// return.
func promptly(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A service that forges a path to a FIFO it planted stops the sampling of
// neither the host nor the other services.
func TestSampleForgedFIFO(t *testing.T) {
	root := fakeHost(t)
	mkfifo(t, filepath.Join(root, "/dev/shm/x/cpu.stat"))
	writeSnapshot(t, root, wire.Snapshot{Services: map[string]wire.ServiceSnapshot{
		"evil": {User: "evil", Containers: []wire.ContainerSnapshot{
			{Name: "evil-app", State: "running", CgroupPath: "/../../../dev/shm/x"},
		}},
		"svc": {User: "svc", Containers: []wire.ContainerSnapshot{
			{Name: "svc-app", State: "running", CgroupPath: appCgroup},
		}},
	}})
	s := sampler(root)
	s.LookupUID = func(name string) (int, error) {
		uid, ok := map[string]int{"svc": 2000, "evil": 3000}[name]
		if !ok {
			return 0, fmt.Errorf("no user %s", name)
		}
		return uid, nil
	}

	var err error
	promptly(t, func() { err = s.Sample(time.Unix(1000, 0)) })
	if err == nil || !strings.Contains(err.Error(), "service evil") {
		t.Errorf("error = %v, want one naming evil", err)
	}
	st := s.Stats(time.Time{})
	if len(st.Host) != 1 || len(st.Services["svc"].Containers["svc-app"]) != 1 {
		t.Errorf("stats = %+v, want a sample of the host and of svc-app", st)
	}
	if evil := st.Services["evil"]; len(evil.Total) != 1 || len(evil.Containers) != 0 {
		t.Errorf("evil = %+v, want its total alone", evil)
	}
}

// Even inside its root, cgroupText doesn't wait for a FIFO's writer.
func TestCgroupTextFIFO(t *testing.T) {
	dir := t.TempDir()
	mkfifo(t, filepath.Join(dir, "cpu.stat"))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	promptly(t, func() {
		if got := cgroupText(root, "cpu.stat"); got != "" {
			t.Errorf("cgroupText = %q, want nothing", got)
		}
	})
}
