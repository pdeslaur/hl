package systemd

import (
	"context"
	"fmt"
	"strings"
	"testing"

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

func TestUserManagerStatus(t *testing.T) {
	user := bundle.Manager{Init: bundle.Systemd, User: "svc"}
	f := &fakeOutput{out: map[string]string{
		"systemctl --user -M svc@.host list-units --state=failed --plain --no-legend --full": "svc-pod.service loaded failed failed svc pod\napp.service loaded failed failed app\n",
		"systemctl --user -M svc@.host show --property=Id,ActiveState,SubState -- svc-pod.service podman-auto-update.timer app.service": "Id=svc-pod.service\nActiveState=failed\nSubState=failed\n\n" +
			"Id=podman-auto-update.timer\nActiveState=active\nSubState=waiting\n\n" +
			"Id=app.service\nActiveState=failed\nSubState=failed\n",
	}}
	got, err := Driver{Output: f.run}.Status(context.Background(), user, []string{"svc-pod.service", "podman-auto-update.timer"})
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.UnitStatus{
		{Name: "svc-pod.service", Manager: user, Active: "failed", Sub: "failed"},
		{Name: "podman-auto-update.timer", Manager: user, Active: "active", Sub: "waiting"},
		{Name: "app.service", Manager: user, Active: "failed", Sub: "failed", Undeclared: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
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
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}
	if len(f.cmds) != 1 {
		t.Errorf("commands: %q", f.cmds)
	}
}
