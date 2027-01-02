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

// The timer's oneshot heals every share, in the order of mount points, each
// with the services whose pods mount it.
func TestHealUnits(t *testing.T) {
	files := render(t, &NFS{Server: "nas", Mounts: map[string]Mount{
		"/mnt/nas/media":   {Export: "/media", Pods: []string{"jellyfin", "sonarr"}},
		"/mnt/nas/backups": {Export: "/backups"},
	}})
	service := files["/etc/systemd/system/nfs-heal.service"].Parts[0].Text
	want := "ExecStart=" + healScript + " /mnt/nas/backups /mnt/nas/media=jellyfin,sonarr\n"
	if !strings.Contains(service, want) {
		t.Errorf("service = %q, want it to hold %q", service, want)
	}
	// A boot's own mounts finish first, so they aren't taken for healed ones.
	if want := "After=mnt-nas-backups.mount mnt-nas-media.mount\n"; !strings.Contains(service, want) {
		t.Errorf("service = %q, want it to hold %q", service, want)
	}
	// 10 minutes for each of the 2 shares, and 10 seconds for each of the 2 pods.
	if want := "\nTimeoutStartSec=1220\n"; !strings.Contains(service, want) {
		t.Errorf("service = %q, want it to hold %q", service, want)
	}
	if f, ok := files["/etc/systemd/system/nfs-heal.timer"]; !ok || f.Unit != "nfs-heal.timer" {
		t.Errorf("timer = %+v, want it to start nfs-heal.timer", f)
	}
	if f := files[healScript]; f.Mode != 0o755 {
		t.Errorf("%s mode = %o, want 0755", healScript, f.Mode)
	}
}

// A host without shares gets no healing.
func TestHealWithoutMounts(t *testing.T) {
	files := render(t, &NFS{Server: "nas"})
	if _, ok := files[healScript]; ok {
		t.Errorf("%s added without shares", healScript)
	}
}

// stubs are the commands nfs-heal runs. A share named down isn't mounted.
// stat fails as a share named stale or hung would: ESTALE at once, or killed
// by timeout with no output. umount and systemctl, but for is-active, record
// their arguments in $CALLS, after the timeout they run under, if any;
// systemctl fails when $SYSTEMCTL_FAILS is set, or when its arguments contain
// $SYSTEMCTL_FAIL_MATCH. timeout kills a command whose line holds $HANGS.
var stubs = map[string]string{
	"timeout": `export LIMIT="timeout $1 $2 $3 "; shift 3
case "$*" in *"${HANGS:-no command}"*) "$@"; exit 137 ;; esac
exec "$@"`,
	"stat": `case "$4" in
*stale*) echo "stat: cannot read file system information for '$4': Stale file handle" >&2; exit 1 ;;
*hung*) exit 137 ;;
esac
echo "$4"`,
	"systemd-escape": `echo "$(echo "${3#/}" | tr / -).mount"`,
	"umount":         `echo "${LIMIT:-}umount $*" >> "$CALLS"`,
	"systemctl": `if [ "$1" = is-active ]; then case "$3" in *down*) exit 3 ;; esac; exit 0; fi
echo "${LIMIT:-}systemctl $*" >> "$CALLS"
if [ -n "${SYSTEMCTL_FAIL_MATCH:-}" ]; then case "$*" in *"$SYSTEMCTL_FAIL_MATCH"*) exit 1 ;; esac; fi
[ -z "${SYSTEMCTL_FAILS:-}" ]`,
}

// runHeal runs the rendered script on args with the stubs first on PATH,
// returning its output, the commands it ran, and its error.
func runHeal(t *testing.T, env []string, args ...string) (string, string, error) {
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
	script := filepath.Join(dir, "nfs-heal")
	text := render(t, &NFS{Server: "nas", Mounts: map[string]Mount{"/mnt/a": {Export: "/a"}}})[healScript].Parts[0].Text
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "calls")
	cmd := exec.Command("/bin/sh", append([]string{script}, args...)...)
	cmd.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "CALLS=" + calls}, env...)
	out, err := cmd.Output()
	recorded, _ := os.ReadFile(calls)
	return string(out), string(recorded), err
}

// Only a stale share is remounted, and its running pods restarted: a mounted
// share that doesn't answer is left alone.
func TestHealRemountsStale(t *testing.T) {
	out, calls, err := runHeal(t, nil, "/mnt/nas/ok=a", "/mnt/nas/stale=a,b", "/mnt/nas/hung=a")
	if err != nil {
		t.Fatalf("err = %v, output %q", err, out)
	}
	want := "timeout -s KILL 10 umount -l -c -- /mnt/nas/stale\n" +
		"systemctl restart mnt-nas-stale.mount\n" +
		"timeout -s KILL 10 systemctl --user -M a@ --no-block try-restart -- a-pod.service\n" +
		"timeout -s KILL 10 systemctl --user -M b@ --no-block try-restart -- b-pod.service\n"
	if calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if want := "<4>nfs-heal: remounted /mnt/nas/stale\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// A share left unmounted, as when the server was still booting, is mounted,
// and its running pods restarted.
func TestHealMountsDown(t *testing.T) {
	out, calls, err := runHeal(t, nil, "/mnt/nas/down=a", "/mnt/nas/ok")
	if err != nil {
		t.Fatalf("err = %v, output %q", err, out)
	}
	want := "systemctl start mnt-nas-down.mount\n" +
		"timeout -s KILL 10 systemctl --user -M a@ --no-block try-restart -- a-pod.service\n"
	if calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if want := "<4>nfs-heal: mounted /mnt/nas/down\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// A share no pod mounts restarts nothing.
func TestHealWithoutPods(t *testing.T) {
	_, calls, err := runHeal(t, nil, "/mnt/nas/down")
	if err != nil {
		t.Fatal(err)
	}
	if want := "systemctl start mnt-nas-down.mount\n"; calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
}

// A failed mount or remount is reported, restarts no pod, and fails the unit.
func TestHealFails(t *testing.T) {
	for _, tc := range []struct{ share, want string }{
		{"/mnt/nas/stale", "<3>nfs-heal: remounting /mnt/nas/stale failed\n"},
		{"/mnt/nas/down", "<3>nfs-heal: mounting /mnt/nas/down failed\n"},
	} {
		out, calls, err := runHeal(t, []string{"SYSTEMCTL_FAILS=1"}, tc.share+"=a")
		if err == nil {
			t.Errorf("%s: err = nil, want the failure to fail the unit", tc.share)
		}
		if out != tc.want {
			t.Errorf("%s: output = %q, want %q", tc.share, out, tc.want)
		}
		if strings.Contains(calls, "try-restart") {
			t.Errorf("%s: calls = %q, want no pod restarted", tc.share, calls)
		}
	}
}

// A pod that fails to restart is reported and fails the unit, and the share's
// other pods still restart.
func TestHealPodRestartFails(t *testing.T) {
	out, calls, err := runHeal(t, []string{"SYSTEMCTL_FAIL_MATCH=a-pod.service"}, "/mnt/nas/stale=a,b")
	if err == nil {
		t.Error("err = nil, want the failure to fail the unit")
	}
	want := "<4>nfs-heal: remounted /mnt/nas/stale\n" +
		"<3>nfs-heal: restarting a's pod failed\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if want := "systemctl --user -M b@ --no-block try-restart -- b-pod.service\n"; !strings.Contains(calls, want) {
		t.Errorf("calls = %q, want them to hold %q", calls, want)
	}
}

// A share that fails to mount is reported and fails the unit, and the next
// share is still healed.
func TestHealContinuesAfterFailedShare(t *testing.T) {
	out, calls, err := runHeal(t, []string{"SYSTEMCTL_FAIL_MATCH=mnt-nas-down.mount"}, "/mnt/nas/down=a", "/mnt/nas/stale=b")
	if err == nil {
		t.Error("err = nil, want the failure to fail the unit")
	}
	want := "<3>nfs-heal: mounting /mnt/nas/down failed\n" +
		"<4>nfs-heal: remounted /mnt/nas/stale\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if want := "systemctl --user -M b@ --no-block try-restart -- b-pod.service\n"; !strings.Contains(calls, want) {
		t.Errorf("calls = %q, want them to hold %q", calls, want)
	}
	if strings.Contains(calls, "a-pod.service") {
		t.Errorf("calls = %q, want a's pod left alone", calls)
	}
}

// A pod whose user manager doesn't take the restart in time fails the unit,
// but the next pods and shares are still handled.
func TestHealPodHangs(t *testing.T) {
	out, calls, err := runHeal(t, []string{"HANGS=a-pod.service"}, "/mnt/nas/down=a,b", "/mnt/nas/stale=c")
	if err == nil {
		t.Error("err = nil, want the failure to fail the unit")
	}
	want := "systemctl start mnt-nas-down.mount\n" +
		"timeout -s KILL 10 systemctl --user -M a@ --no-block try-restart -- a-pod.service\n" +
		"timeout -s KILL 10 systemctl --user -M b@ --no-block try-restart -- b-pod.service\n" +
		"timeout -s KILL 10 umount -l -c -- /mnt/nas/stale\n" +
		"systemctl restart mnt-nas-stale.mount\n" +
		"timeout -s KILL 10 systemctl --user -M c@ --no-block try-restart -- c-pod.service\n"
	if calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	want = "<4>nfs-heal: mounted /mnt/nas/down\n" +
		"<3>nfs-heal: restarting a's pod failed\n" +
		"<4>nfs-heal: remounted /mnt/nas/stale\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// An unmount that hangs is given up on: its share is still remounted, and the
// next one handled.
func TestHealUnmountHangs(t *testing.T) {
	out, calls, err := runHeal(t, []string{"HANGS=umount"}, "/mnt/nas/stale=a", "/mnt/nas/down=b")
	if err != nil {
		t.Fatalf("err = %v, output %q", err, out)
	}
	want := "timeout -s KILL 10 umount -l -c -- /mnt/nas/stale\n" +
		"systemctl restart mnt-nas-stale.mount\n" +
		"timeout -s KILL 10 systemctl --user -M a@ --no-block try-restart -- a-pod.service\n" +
		"systemctl start mnt-nas-down.mount\n" +
		"timeout -s KILL 10 systemctl --user -M b@ --no-block try-restart -- b-pod.service\n"
	if calls != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if want := "<4>nfs-heal: remounted /mnt/nas/stale\n<4>nfs-heal: mounted /mnt/nas/down\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}
