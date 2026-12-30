// Package asuser builds the commands the agent's frequent queries run as a
// service's user.
package asuser

import (
	"fmt"
	"strconv"
)

// Setpriv returns the command running args as user, whose ids lookup returns,
// from /, which every user may enter, through setpriv rather than runuser:
// runuser opens a PAM session, whose two journal lines for each query, every
// minute, would outweigh the host's other logs. --reset-env sets HOME, USER
// and PATH from the user's passwd entry, as rootless podman finds its
// containers under HOME.
func Setpriv(lookup func(name string) (uid, gid int, ok bool, err error), user string, args ...string) (string, []string, error) {
	uid, gid, ok, err := lookup(user)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, fmt.Errorf("no user %s", user)
	}
	return "setpriv", append([]string{
		"--reuid=" + strconv.Itoa(uid), "--regid=" + strconv.Itoa(gid), "--init-groups", "--reset-env", "--",
		"env", "-C", "/", fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
	}, args...), nil
}
