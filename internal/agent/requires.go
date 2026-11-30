package agent

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// version matches the first x.y.z a program's --version prints.
var version = regexp.MustCompile(`\d+\.\d+\.\d+`)

// checkRequires checks the programs the bundles require against their
// minimum versions, but those a package in pending installs: they are
// checked once installed.
func (a *Agent) checkRequires(ctx context.Context, bundles []*wire.Resolved, pending map[string]bool) error {
	checked := map[bundle.Requirement]bool{}
	for _, res := range bundles {
		for _, r := range res.Requires {
			if checked[r] || pending[r.Program] {
				continue
			}
			checked[r] = true
			out, err := a.System.Command(ctx, nil, r.Program, "--version")
			if err != nil {
				return fmt.Errorf("%s %s or later is required: %w", r.Program, r.MinVersion, err)
			}
			v := version.FindString(string(out))
			if v == "" {
				return fmt.Errorf("%s %s or later is required; its version is unknown: %q", r.Program, r.MinVersion, strings.TrimSpace(string(out)))
			}
			if older(v, r.MinVersion) {
				return fmt.Errorf("%s %s is older than %s, which hl requires", r.Program, v, r.MinVersion)
			}
		}
	}
	return nil
}

// older reports whether version v, x.y.z, is older than min.
func older(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range 3 {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}

// userGenerator is podman's quadlet generator for users' managers.
const userGenerator = "/usr/lib/systemd/user-generators/podman-user-generator"

// checkQuadlets runs the host's own quadlet generator, dry, as each of
// users, failing on the units it can't convert: hl
// validates them with the podman it links, which may know keys the host's
// doesn't.
func (a *Agent) checkQuadlets(ctx context.Context, users []bundle.User) error {
	if _, err := os.Stat(a.path(userGenerator)); err != nil {
		return nil
	}
	for _, u := range users {
		_, err := a.System.Command(ctx, nil, "runuser", "-u", u.Name, "--",
			"env", "-C", u.Home, fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", u.UID),
			userGenerator, "-dryrun")
		if err != nil {
			return fmt.Errorf("%s's quadlets: %w", u.Name, err)
		}
	}
	return nil
}
