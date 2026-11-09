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
