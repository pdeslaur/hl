package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/internal/wire"
)

// lingerDir holds one file per user whose systemd manager starts at boot.
const lingerDir = "/var/lib/systemd/linger"

// userManagerTimeout bounds the wait for a user's systemd manager.
const userManagerTimeout = 30 * time.Second

func (a *Agent) applyUser(ctx context.Context, op userOp) error {
	u := op.user
	log := clog.FromContext(ctx).With("user", u.Name)
	if op.create {
		// -f: succeed if the group already exists.
		if err := a.System.Run(ctx, "groupadd", "-f", "-g", strconv.Itoa(u.GID), u.Name); err != nil {
			return err
		}
		if err := a.System.Run(ctx, "useradd", "-u", strconv.Itoa(u.UID), "-g", strconv.Itoa(u.GID),
			"-d", u.Home, "-m", "-s", u.Shell, u.Name); err != nil {
			return err
		}
		log.Info("created user", "uid", u.UID)
	}
	if !op.linger {
		return nil
	}
	if err := a.System.Run(ctx, "loginctl", "enable-linger", u.Name); err != nil {
		return err
	}
	log.Info("enabled lingering")

	// Units of the user's manager can only be managed once it runs.
	unit := fmt.Sprintf("user@%d.service", u.UID)
	deadline := time.Now().Add(userManagerTimeout)
	for {
		err := a.System.Run(ctx, "systemctl", "is-active", "--quiet", unit)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s not active after %s", unit, userManagerTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// minRemovableUID is the lowest uid an apply may delete: below it are system
// users, which no service owns.
const minRemovableUID = 1000

// planUserRemoval returns the removal of a user, or ok false if it doesn't
// exist. Only a user hl created for the scope may go: the manifest records
// it for the scope, or, in manifests written before users were recorded, the
// scope's files are the user's. It refuses system users, and users owning a
// file another scope manages.
func (a *Agent) planUserRemoval(name, scope string, m *wire.Manifest) (op userRemoval, ok bool, err error) {
	uid, _, ok, err := a.System.LookupUser(name)
	if err != nil || !ok {
		return op, false, err
	}
	if uid < minRemovableUID {
		return op, false, fmt.Errorf("user %s has uid %d: refusing to remove a system user", name, uid)
	}
	if m == nil {
		m = &wire.Manifest{}
	}
	created := m.Users[name] == scope
	for path, f := range m.Files {
		if owner, _, _ := strings.Cut(f.Owner, ":"); owner == name {
			if f.Scope != scope {
				return op, false, fmt.Errorf("user %s owns %s, managed by %s", name, path, f.Scope)
			}
			created = true
		}
	}
	if !created {
		return op, false, fmt.Errorf("user %s wasn't created by hl for %s: refusing to remove it", name, scope)
	}
	return userRemoval{name: name, uid: uid}, true, nil
}

// removeUser stops the user's systemd manager, and with it every process of
// the user, then deletes the user, its group and its home.
func (a *Agent) removeUser(ctx context.Context, op userRemoval) error {
	if err := a.System.Run(ctx, "loginctl", "disable-linger", op.name); err != nil {
		return err
	}
	if err := a.System.Run(ctx, "systemctl", "stop", fmt.Sprintf("user@%d.service", op.uid)); err != nil {
		return err
	}
	if err := a.System.Run(ctx, "userdel", "-r", op.name); err != nil {
		return err
	}
	clog.FromContext(ctx).Info("removed user", "user", op.name, "uid", op.uid)
	return nil
}

// OS is the System of the machine the agent runs on.
type OS struct{}

// LookupUser looks the user up in the system's user database.
func (OS) LookupUser(name string) (int, int, bool, error) {
	u, err := user.Lookup(name)
	if _, ok := errors.AsType[user.UnknownUserError](err); ok {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, false, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, false, err
	}
	return uid, gid, true, nil
}

// Run runs the command, including its output in the error if it fails.
func (OS) Run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(out.String()); s != "" {
			return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, s)
		}
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func (OS) Command(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(stderr.String()); s != "" {
			return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, s)
		}
		return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

const (
	// queryWaitDelay is how long a query's children may hold its output open
	// once it exits or is killed.
	queryWaitDelay = 2 * time.Second
	// maxQueryOutput is far above what podman inspect prints for a service's
	// containers, about 15 KiB each.
	maxQueryOutput = 1 << 20
	// maxQueryStderr is how much of the end of a query's stderr its error
	// keeps.
	maxQueryStderr = 4 << 10
	// maxQueryArgs is how much of the start of a query's arguments its error
	// keeps.
	maxQueryArgs = 1 << 10
)

var (
	errQueryTimeout = errors.New("timed out")
	errQueryOutput  = fmt.Errorf("too much output: over %d bytes", maxQueryOutput)
)

func (OS) Query(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = queryWaitDelay
	stdout := limitedBuffer{exceeded: func() { cancel(errQueryOutput) }}
	var stderr tailBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.b, nil
	}
	// Run says how the command ended, such as "signal: killed", not why.
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, context.DeadlineExceeded):
		err = errQueryTimeout
	case cause != nil:
		err = cause
	case errors.Is(err, exec.ErrWaitDelay):
		err = fmt.Errorf("a process it left behind holds its output open: %w", err)
	}
	joined := strings.Join(args, " ")
	if len(joined) > maxQueryArgs {
		joined = joined[:maxQueryArgs] + "..."
	}
	if s := strings.TrimSpace(string(stderr.b)); s != "" {
		return nil, fmt.Errorf("%s %s: %w: %s", name, joined, err, s)
	}
	return nil, fmt.Errorf("%s %s: %w", name, joined, err)
}

// limitedBuffer keeps up to maxQueryOutput bytes, and calls exceeded, then
// fails, on a write past them.
type limitedBuffer struct {
	b        []byte
	exceeded func()
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if len(l.b)+len(p) > maxQueryOutput {
		l.exceeded()
		return 0, errQueryOutput
	}
	l.b = append(l.b, p...)
	return len(p), nil
}

// tailBuffer keeps the last maxQueryStderr bytes written to it.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if n := len(t.b) - maxQueryStderr; n > 0 {
		t.b = append(t.b[:0], t.b[n:]...)
	}
	return len(p), nil
}
