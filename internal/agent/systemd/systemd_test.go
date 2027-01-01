package systemd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// fakeOutput answers systemctl with canned output keyed by its arguments.
type fakeOutput struct {
	out  map[string]string
	cmds []string
}

func (f *fakeOutput) run(_ context.Context, name string, args ...string) ([]byte, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.cmds = append(f.cmds, cmd)
	out, ok := f.out[cmd]
	if !ok {
		return nil, fmt.Errorf("unexpected command %s", cmd)
	}
	return []byte(out), nil
}

// asSvc starts a query of svc's manager.
const asSvc = "setpriv --reuid=2001 --regid=2001 --init-groups --reset-env -- env -C / XDG_RUNTIME_DIR=/run/user/2001 systemctl --user "

func lookupSvc(name string) (int, int, bool, error) {
	if name != "svc" {
		return 0, 0, false, nil
	}
	return 2001, 2001, true, nil
}

func TestUserManagerStatus(t *testing.T) {
	user := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	f := &fakeOutput{out: map[string]string{
		asSvc + "list-units --state=failed --plain --no-legend --full": "svc-pod.service loaded failed failed svc pod\napp.service loaded failed failed app\n",
		asSvc + "show --property=Id,ActiveState,SubState -- svc-pod.service podman-auto-update.timer app.service": "Id=svc-pod.service\nActiveState=failed\nSubState=failed\n\n" +
			"Id=podman-auto-update.timer\nActiveState=active\nSubState=waiting\n\n" +
			"Id=app.service\nActiveState=failed\nSubState=failed\n",
	}}
	got, err := Driver{Output: f.run, LookupUser: lookupSvc}.Status(context.Background(), user, []string{"svc-pod.service", "podman-auto-update.timer"})
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.UnitStatus{
		{Name: "svc-pod.service", Manager: user, Active: "failed", Sub: "failed"},
		{Name: "podman-auto-update.timer", Manager: user, Active: "active", Sub: "waiting"},
		{Name: "app.service", Manager: user, Active: "failed", Sub: "failed", Undeclared: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("status:\n got %#v\nwant %#v", got, want)
	}
}

// The system manager runs every scope's units: its other failed units
// aren't any one scope's.
func TestSystemManagerStatus(t *testing.T) {
	system := bundle.Manager{Init: bundle.Systemd}
	f := &fakeOutput{out: map[string]string{
		"systemctl show --property=Id,ActiveState,SubState -- svc-backup.timer": "Id=svc-backup.timer\nActiveState=active\nSubState=waiting\n",
	}}
	got, err := Driver{Output: f.run}.Status(context.Background(), system, []string{"svc-backup.timer"})
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.UnitStatus{{Name: "svc-backup.timer", Manager: system, Active: "active", Sub: "waiting"}}
	if !slices.Equal(got, want) {
		t.Errorf("status:\n got %#v\nwant %#v", got, want)
	}
	if len(f.cmds) != 1 {
		t.Errorf("commands: %q", f.cmds)
	}
}

func TestSnapshot(t *testing.T) {
	user := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	f := &fakeOutput{out: map[string]string{
		// svc-old.service, a container the spec dropped, failed.
		asSvc + "list-units --state=failed --plain --no-legend --full": "svc-old.service loaded failed failed old\nsvc-pod.service loaded failed failed pod\n",
		asSvc + "--timestamp=unix show --property=Id,ActiveState,SubState,StateChangeTimestamp,NRestarts,Job,Result,ExecMainStatus -- svc-pod.service svc-backup.timer svc-app.service svc-old.service": "Id=svc-pod.service\nActiveState=active\nSubState=running\nStateChangeTimestamp=@1765580000\nNRestarts=2\nJob=\nResult=success\nExecMainStatus=0\n\n" +
			"Id=svc-backup.timer\nActiveState=inactive\nSubState=dead\nStateChangeTimestamp=\nNRestarts=[not set]\nResult=success\nExecMainStatus=0\n\n" +
			// Waits for another unit.
			"Id=svc-app.service\nActiveState=inactive\nSubState=dead\nStateChangeTimestamp=\nNRestarts=0\nJob=1234\nResult=success\nExecMainStatus=0\n\n" +
			"Id=svc-old.service\nActiveState=failed\nSubState=failed\nStateChangeTimestamp=@1765500000\nNRestarts=5\nResult=exit-code\nExecMainStatus=1\n",
	}}
	got, err := Driver{Output: f.run, LookupUser: lookupSvc}.Snapshot(context.Background(), user, []string{"svc-pod.service", "svc-backup.timer", "svc-app.service"})
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.UnitSnapshot{
		{Name: "svc-pod.service", Manager: user, Active: "active", Sub: "running", Since: time.Unix(1765580000, 0).UTC(), Restarts: 2, Result: "success"},
		{Name: "svc-backup.timer", Manager: user, Active: "inactive", Sub: "dead", Result: "success"},
		{Name: "svc-app.service", Manager: user, Active: "inactive", Sub: "dead", Job: 1234, Result: "success"},
		{Name: "svc-old.service", Manager: user, Active: "failed", Sub: "failed", Since: time.Unix(1765500000, 0).UTC(), Restarts: 5, Result: "exit-code", ExitStatus: 1, Undeclared: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("snapshot:\n got %#v\nwant %#v", got, want)
	}
}

func TestSnapshotRejectsTimestamp(t *testing.T) {
	system := bundle.Manager{Init: bundle.Systemd}
	f := &fakeOutput{out: map[string]string{
		"systemctl --timestamp=unix show --property=Id,ActiveState,SubState,StateChangeTimestamp,NRestarts,Job,Result,ExecMainStatus -- svc-backup.timer": "Id=svc-backup.timer\nStateChangeTimestamp=Sat 2026-12-12 17:12:58 PST\n",
	}}
	_, err := Driver{Output: f.run}.Snapshot(context.Background(), system, []string{"svc-backup.timer"})
	if err == nil || !strings.Contains(err.Error(), "isn't @<seconds>") {
		t.Errorf("error = %v, want one about the timestamp", err)
	}
}

func TestUserManagerStatusWithoutUser(t *testing.T) {
	gone := bundle.Manager{Init: bundle.Systemd, User: "gone"}
	f := &fakeOutput{}
	_, err := Driver{Output: f.run, LookupUser: lookupSvc}.Status(context.Background(), gone, []string{"gone-pod.service"})
	if err == nil || !strings.Contains(err.Error(), "no user gone") {
		t.Errorf("error = %v, want one about the missing user", err)
	}
	if len(f.cmds) != 0 {
		t.Errorf("commands: %q", f.cmds)
	}
}

func TestStatusRejectsMissingBlock(t *testing.T) {
	system := bundle.Manager{Init: bundle.Systemd}
	f := &fakeOutput{out: map[string]string{
		"systemctl show --property=Id,ActiveState,SubState -- a.service b.service": "Id=a.service\nActiveState=active\nSubState=running\n",
	}}
	_, err := Driver{Output: f.run}.Status(context.Background(), system, []string{"a.service", "b.service"})
	if err == nil || err.Error() != "systemctl show: 1 blocks for 2 units" {
		t.Errorf("error = %v, want one about the block count", err)
	}
}
