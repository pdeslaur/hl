package agent

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

// secretOp is a podman secret to create or replace.
type secretOp struct {
	secret bundle.ResolvedSecret
	user   bundle.User
}

// hashLabel holds the sha256 of a secret's value, so the agent can tell
// whether it changed without reading it. Only the secret's user can read
// the label, and that user can read the value too.
const hashLabel = "hash"

// podman returns the command running podman as u, in its home, without a
// login shell.
func podman(u bundle.User, args ...string) (string, []string) {
	return "runuser", append([]string{
		"-u", u.Name, "--",
		"env", "-C", u.Home, fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", u.UID),
		"podman",
	}, args...)
}

// planSecret compares a secret's label with its value's hash. It returns the
// kind of write needed, or "" if the secret is current. A user the apply
// creates has no secrets yet.
func (a *Agent) planSecret(ctx context.Context, res *bundle.Resolved, s bundle.ResolvedSecret, userCreated bool) (secretOp, bundle.ChangeKind, error) {
	op := secretOp{secret: s}
	var found bool
	for _, u := range res.Users {
		if u.Name == s.User {
			op.user, found = u, true
		}
	}
	if !found {
		return op, "", fmt.Errorf("podman secret %s: user %s is not in the bundle", s.Name, s.User)
	}
	if userCreated {
		return op, bundle.Create, nil
	}
	name, args := podman(op.user, "secret", "inspect", s.Name, "--format", "{{.Spec.Labels."+hashLabel+"}}")
	out, err := a.System.Command(ctx, nil, name, args...)
	switch label := strings.TrimSpace(string(out)); {
	case err != nil:
		// podman fails when the secret doesn't exist.
		return op, bundle.Create, nil
	case label == s.SHA256:
		return op, "", nil
	default:
		return op, bundle.Update, nil
	}
}

func (a *Agent) applySecret(ctx context.Context, op secretOp, value []byte) error {
	name, args := podman(op.user, "secret", "create", "--replace",
		"--label", hashLabel+"="+op.secret.SHA256, op.secret.Name, "-")
	if _, err := a.System.Command(ctx, bytes.NewReader(value), name, args...); err != nil {
		return fmt.Errorf("podman secret %s: %w", op.secret.Name, err)
	}
	clog.FromContext(ctx).Info("wrote podman secret", "user", op.user.Name, "name", op.secret.Name)
	return nil
}
