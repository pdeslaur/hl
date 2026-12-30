package lego

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pdeslaur/hl/bundle"
)

// instance is a lego instance whose scripts run on this machine, with a
// renew that does nothing.
type instance struct {
	loop, init string
}

func newInstance(t *testing.T, name string) instance {
	t.Helper()
	dir := t.TempDir()
	in := instance{loop: filepath.Join(dir, "renew-loop"), init: filepath.Join(dir, name)}
	for _, f := range renderInitD(t, dir, name).Files {
		switch f.Path {
		case in.loop:
			writeScript(t, in.loop, f.Parts[0].Text)
		case bundle.InitDDir + "/" + name:
			writeScript(t, in.init, f.Parts[0].Text)
		}
	}
	writeScript(t, filepath.Join(dir, "renew"), "#!/bin/sh\n")
	return in
}

func writeScript(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// start starts a command in its own process group, killed when the test ends
// with all it left behind, such as a loop's sleep.
func start(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	return cmd
}

// run runs the init script with verb, which must succeed.
func (in instance) run(t *testing.T, verb string) {
	t.Helper()
	if err := start(t, in.init, verb).Wait(); err != nil {
		t.Fatalf("%s %s: %v", in.init, verb, err)
	}
}

// active reports what the init script's status says.
func (in instance) active(t *testing.T) bool {
	t.Helper()
	return start(t, in.init, "status").Wait() == nil
}

// pids returns the processes running the instance's loop.
func (in instance) pids(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	var pids []string
	for _, f := range files {
		// A process may end before it's read.
		if b, err := os.ReadFile(f); err == nil && string(b) == "/bin/sh\x00"+in.loop+"\x00" {
			pids = append(pids, filepath.Base(filepath.Dir(f)))
		}
	}
	return pids
}

// await waits until n processes run the instance's loop: one started in the
// background takes a moment to show, and the loop forks to run its commands.
func (in instance) await(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		pids := in.pids(t)
		if len(pids) == n {
			time.Sleep(50 * time.Millisecond)
			if slices.Equal(in.pids(t), pids) {
				return pids
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: loops = %v, want %d", in.loop, pids, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestInitScriptInstances(t *testing.T) {
	a, b := newInstance(t, "S98lego-a"), newInstance(t, "S99lego-b")

	// Processes that name a's loop without being it.
	other := start(t, "/bin/sh", "-c", "sleep 60; :", a.loop)
	sleep := start(t, "sleep", "60")
	if a.active(t) {
		t.Error("a is active before it starts")
	}

	a.run(t, "start")
	first := a.await(t, 1)
	if b.active(t) {
		t.Error("b is active when only a runs")
	}
	b.run(t, "start")
	bPIDs := b.await(t, 1)

	a.run(t, "start")
	if got := a.await(t, 1); !slices.Equal(got, first) {
		t.Errorf("starting a again: loops = %v, want %v", got, first)
	}
	a.run(t, "restart")
	if got := a.await(t, 1); slices.Equal(got, first) {
		t.Errorf("restarting a left its loop %v", got)
	}
	a.run(t, "stop")
	a.await(t, 0)
	if a.active(t) {
		t.Error("a is active after it stops")
	}
	a.run(t, "stop") // stopping what doesn't run succeeds

	if got := b.await(t, 1); !slices.Equal(got, bPIDs) || !b.active(t) {
		t.Errorf("b's loops = %v, want %v untouched", got, bPIDs)
	}
	for _, cmd := range []*exec.Cmd{other, sleep} {
		var ws syscall.WaitStatus
		if pid, err := syscall.Wait4(cmd.Process.Pid, &ws, syscall.WNOHANG, nil); pid != 0 || err != nil {
			t.Errorf("%v ended: %v, %v", cmd.Args, ws, err)
		}
	}
}

// An upgrade replaces the scripts, then restarts: the loops the earlier
// version started, even two of them, give way to one.
func TestInitScriptUpgrade(t *testing.T) {
	in := newInstance(t, "S99lego-renew")
	text, err := os.ReadFile(in.loop)
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "lego-renew.pid")
	writeScript(t, in.loop, strings.Replace(string(text), "\n", "\necho $$ > "+pidFile+"\n", 1))
	for range 2 {
		cmd := start(t, in.loop)
		go cmd.Process.Wait() // reaps it, as init does
	}
	old := in.await(t, 2)

	if err := os.Remove(in.loop); err != nil {
		t.Fatal(err)
	}
	writeScript(t, in.loop, string(text))
	in.run(t, "restart")
	if got := in.await(t, 1); slices.Contains(old, got[0]) {
		t.Errorf("loop %v is one of the old %v", got, old)
	}
}
