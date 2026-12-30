package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// secretOp is a podman secret to create or replace.
type secretOp struct {
	secret wire.ResolvedSecret
	user   bundle.User
}

// hashLabel holds the sha256 of a secret's value, so the agent can tell
// whether it changed without reading it. Only the secret's user can read
// the label, and that user can read the value too.
const hashLabel = "hash"

// asUser returns the command running args as u, in its home, without a login
// shell. runuser opens a PAM session, which logs to the journal: frequent
// queries go through asuser.Setpriv instead.
func asUser(u bundle.User, args ...string) (string, []string) {
	return "runuser", append([]string{
		"-u", u.Name, "--",
		"env", "-C", u.Home, fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", u.UID),
	}, args...)
}

// podman returns the command running podman as u.
func podman(u bundle.User, args ...string) (string, []string) {
	return asUser(u, append([]string{"podman"}, args...)...)
}

// planSecret compares a secret's label with its value's hash. It returns the
// kind of write needed, or "" if the secret is current. A user the apply
// creates has no secrets yet.
func (a *Agent) planSecret(ctx context.Context, res *wire.Resolved, s wire.ResolvedSecret, userCreated bool) (secretOp, wire.ChangeKind, error) {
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
		return op, wire.Create, nil
	}
	name, args := podman(op.user, "secret", "inspect", s.Name, "--format", "{{.Spec.Labels."+hashLabel+"}}")
	out, err := a.System.Command(ctx, nil, name, args...)
	switch label := strings.TrimSpace(string(out)); {
	case err != nil:
		// podman fails when the secret doesn't exist.
		return op, wire.Create, nil
	case label == s.SHA256:
		return op, "", nil
	default:
		return op, wire.Update, nil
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

// staleSecrets returns the podman secrets of u that hl wrote, labeled with
// their value's hash, but that declared, holding "user/name", no longer has.
// Secrets without the label, such as ones created by hand, are kept.
func (a *Agent) staleSecrets(ctx context.Context, u bundle.User, declared map[string]bool) ([]string, error) {
	name, args := podman(u, "secret", "ls", "--noheading", "--format", "{{.Name}}")
	out, err := a.System.Command(ctx, nil, name, args...)
	if err != nil {
		return nil, fmt.Errorf("listing podman secrets of %s: %w", u.Name, err)
	}
	var stale []string
	for s := range strings.FieldsSeq(string(out)) {
		if declared[u.Name+"/"+s] {
			continue
		}
		name, args := podman(u, "secret", "inspect", s, "--format", "{{.Spec.Labels."+hashLabel+"}}")
		out, err := a.System.Command(ctx, nil, name, args...)
		if err != nil {
			return nil, fmt.Errorf("podman secret %s/%s: %w", u.Name, s, err)
		}
		if isSHA256(strings.TrimSpace(string(out))) {
			stale = append(stale, s)
		}
	}
	slices.Sort(stale)
	return stale, nil
}

// isSHA256 reports whether s is a hex-encoded sha256, as hashLabel holds.
// podman prints "<no value>" for a missing label.
func isSHA256(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

func (a *Agent) removeSecret(ctx context.Context, op secretOp) error {
	name, args := podman(op.user, "secret", "rm", op.secret.Name)
	if _, err := a.System.Command(ctx, nil, name, args...); err != nil {
		return fmt.Errorf("removing podman secret %s/%s: %w", op.user.Name, op.secret.Name, err)
	}
	clog.FromContext(ctx).Info("removed podman secret", "user", op.user.Name, "name", op.secret.Name)
	return nil
}
