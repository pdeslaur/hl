package nfs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// render returns the files the module adds, by path.
func render(t *testing.T, n *NFS) map[string]bundle.File {
	t.Helper()
	bun := &bundle.Bundle{}
	b := modules.NewBuilder(bun, "nas", map[string]string{})
	if err := n.Render(modules.Host{Name: "test"}, b); err != nil {
		t.Fatal(err)
	}
	if err := b.Err(); err != nil {
		t.Fatal(err)
	}
	files := map[string]bundle.File{}
	for _, f := range bun.Files {
		files[f.Path] = f
	}
	return files
}

// The timer's oneshot checks every share, in the order of mount points.
func TestStaleCheckUnits(t *testing.T) {
	files := render(t, &NFS{Server: "nas", Mounts: map[string]Mount{
		"/mnt/nas/media":   {Export: "/media"},
		"/mnt/nas/backups": {Export: "/backups"},
	}})
	service := files["/etc/systemd/system/nfs-stale-check.service"].Parts[0].Text
	want := "ExecStart=" + StaleCheck + " /mnt/nas/backups /mnt/nas/media\n"
	if !strings.Contains(service, want) {
		t.Errorf("service = %q, want it to hold %q", service, want)
	}
	if f, ok := files["/etc/systemd/system/nfs-stale-check.timer"]; !ok || f.Unit != "nfs-stale-check.timer" {
		t.Errorf("timer = %+v, want it to start nfs-stale-check.timer", f)
	}
	if f := files[StaleCheck]; f.Mode != 0o755 {
		t.Errorf("%s mode = %o, want 0755", StaleCheck, f.Mode)
	}
}

// A host without shares gets no check.
func TestStaleCheckWithoutMounts(t *testing.T) {
	files := render(t, &NFS{Server: "nas"})
	if _, ok := files[StaleCheck]; ok {
		t.Errorf("%s added without shares", StaleCheck)
	}
}

// stubs are the commands nfs-stale-check runs. stat fails as a share named
// stale or hung would: ESTALE at once, or killed by timeout with no output.
// umount and systemctl record their arguments in $CALLS; systemctl fails
// when $SYSTEMCTL_FAILS is set.
var stubs = map[string]string{
	"timeout": `shift 3; exec "$@"`,
	"stat": `case "$4" in
*stale*) echo "stat: cannot read file system information for '$4': Stale file handle" >&2; exit 1 ;;
*hung*) exit 137 ;;
esac
echo "$4"`,
	"systemd-escape": `echo "$(echo "${3#/}" | tr / -).mount"`,
	"umount":         `echo "umount $*" >> "$CALLS"`,
	"systemctl":      `echo "systemctl $*" >> "$CALLS"; [ -z "${SYSTEMCTL_FAILS:-}" ]`,
}

// runStaleCheck runs the rendered script on mounts with the stubs first on
// PATH, returning its output, the commands it ran, and its error.
func runStaleCheck(t *testing.T, env []string, mounts ...string) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "nfs-stale-check")
	text := render(t, &NFS{Server: "nas", Mounts: map[string]Mount{"/mnt/a": {Export: "/a"}}})[StaleCheck].Parts[0].Text
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "calls")
	cmd := exec.Command("/bin/sh", append([]string{script}, mounts...)...)
	cmd.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "CALLS=" + calls}, env...)
	out, err := cmd.Output()
	recorded, _ := os.ReadFile(calls)
	return string(out), string(recorded), err
}

// Only a stale share is remounted: one that doesn't answer is left alone.
func TestStaleCheckRemountsStale(t *testing.T) {
	out, calls, err := runStaleCheck(t, nil, "/mnt/nas/ok", "/mnt/nas/stale", "/mnt/nas/hung")
	if err != nil {
		t.Fatalf("err = %v, output %q", err, out)
	}
	if want := "umount -l /mnt/nas/stale\nsystemctl restart mnt-nas-stale.mount\n"; calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if want := "<4>nfs-stale-check: remounted /mnt/nas/stale\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// A failed remount is reported, and fails the unit.
func TestStaleCheckRemountFails(t *testing.T) {
	out, _, err := runStaleCheck(t, []string{"SYSTEMCTL_FAILS=1"}, "/mnt/nas/stale")
	if err == nil {
		t.Error("err = nil, want the failed remount to fail the unit")
	}
	if want := "<3>nfs-stale-check: remounting /mnt/nas/stale failed\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}
