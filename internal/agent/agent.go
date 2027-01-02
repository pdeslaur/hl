// Package agent reconciles a resolved bundle against a host's filesystem and
// init system. It runs on the host as root.
package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// maxDiff bounds the size of the old contents returned for a diff.
const maxDiff = 64 << 10

// Driver runs unit commands ("enable", "start", "restart", "stop" or "disable"),
// reloads a manager after its unit files changed, and reports units' state.
type Driver interface {
	Run(ctx context.Context, u bundle.Unit, verb string) error
	Reload(ctx context.Context, m bundle.Manager) error
	Status(ctx context.Context, m bundle.Manager, units []string) ([]wire.UnitStatus, error)
}

// System looks up and changes what lives outside the filesystem.
type System interface {
	// LookupUser returns a user's ids, or ok false if it doesn't exist.
	LookupUser(name string) (uid, gid int, ok bool, err error)
	// Run runs a command, failing on a non-zero exit.
	Run(ctx context.Context, name string, args ...string) error
	// Command runs a command with stdin, if not nil, and returns its stdout,
	// failing on a non-zero exit.
	Command(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)
	// Query is Command without stdin, for a query run as a service's user,
	// who may hang it or make it print without end: it limits the output, and
	// how long what the command leaves behind may hold it up.
	Query(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Blobs yields file contents keyed by sha256, then io.EOF.
type Blobs interface {
	Next() (sha string, r io.Reader, err error)
}

// Agent reconciles bundles on one host.
type Agent struct {
	// Root prefixes every path: "/" on a host, a temp dir in tests.
	Root string
	// StateDir holds the lock and the manifest, as a path on the host.
	StateDir string
	Drivers  map[bundle.Init]Driver
	System   System
	// SHA256 of the running agent binary, recorded in the manifest.
	SHA256 string
	// Settle is how long a unit that fails to start or restart may take to
	// come up through its manager's restarts before it counts as failed;
	// zero doesn't wait.
	Settle time.Duration
}

func (a *Agent) path(p string) string { return filepath.Join(a.Root, p) }

func (a *Agent) manifestPath() string { return a.path(filepath.Join(a.StateDir, "manifest.json")) }

// ErrLocked is another hl-agent holding the lock.
var ErrLocked = errors.New("try again once it's done")

// lock takes an exclusive lock on the state directory, so two applies can't
// interleave. It fails with ErrLocked at once if another agent holds it.
func (a *Agent) lock() (func(), error) {
	dir := a.path(a.StateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another hl-agent holds %s: %w", f.Name(), ErrLocked)
		}
		return nil, fmt.Errorf("locking %s: %w", f.Name(), err)
	}
	return func() { f.Close() }, nil
}

// Manifest returns the last applied manifest, or nil before the first apply.
func (a *Agent) Manifest() (*wire.Manifest, error) {
	b, err := os.ReadFile(a.manifestPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m wire.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", a.manifestPath(), err)
	}
	if m.Version != wire.ManifestVersion {
		return nil, fmt.Errorf("%s: version %d, want %d", a.manifestPath(), m.Version, wire.ManifestVersion)
	}
	return &m, nil
}

func (a *Agent) writeManifest(m *wire.Manifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.manifestPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.manifestPath())
}

// Observe returns the state on disk of paths.
func (a *Agent) Observe(ctx context.Context, paths []string) (*wire.Observed, error) {
	obs := &wire.Observed{Files: map[string]wire.FileState{}}
	for _, p := range paths {
		if _, ok := obs.Files[p]; ok {
			continue
		}
		st, err := a.stat(p)
		if err != nil {
			return nil, err
		}
		obs.Files[p] = st.FileState
	}
	return obs, nil
}

// diskState is a path as found on disk, with numeric ownership.
type diskState struct {
	wire.FileState
	uid, gid int
}

func (a *Agent) stat(p string) (diskState, error) {
	var st diskState
	err := a.at(p, false, func(d dirFS, rel string) error {
		fi, err := d.Lstat(rel)
		if err != nil {
			return err
		}
		st = diskState{Exists: true, Mode: bundle.Mode(fi.Mode().Perm())}
		if uid, gid, ok := fileOwner(fi); ok {
			st.uid, st.gid = uid, gid
			st.Owner = ownerName(st.uid, st.gid)
		}
		if fi.Mode().IsRegular() {
			st.SHA256, err = hashFile(d, rel)
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return diskState{}, nil
	}
	if err != nil {
		return diskState{}, err
	}
	return st, nil
}

func hashFile(d dirFS, rel string) (string, error) {
	f, _, err := openRegular(d, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// fileOp is what an apply does to one file of the bundle.
type fileOp struct {
	file  wire.ResolvedFile
	uid   int
	gid   int
	write bool // contents differ: write from a blob
	attrs bool // only owner or mode differ
}

type dirOp struct {
	dir      bundle.Dir
	uid, gid int
	create   bool
}

// userOp is what an apply does for one user.
type userOp struct {
	user   bundle.User
	create bool
	linger bool
}

// userRemoval is a user an apply deletes.
type userRemoval struct {
	name string
	uid  int
}

// unitAction is a verb an apply runs on a unit.
type unitAction struct {
	unit bundle.Unit
	verb string
}

// removal is a file an apply deletes or, with empty, empties. Then reload, a
// command line, runs if set. A file with a rule, hlet's to start it, stays if
// removing that rule failed.
type removal struct {
	path   string
	empty  bool
	reload []string
	rule   string
}

type plan struct {
	report         wire.Report
	packages       []string
	users          []userOp
	userRemovals   []userRemoval
	dirs           []dirOp
	files          []fileOp
	removals       []removal
	vlanRemovals   []vlanRemoval
	stops          []bundle.Unit
	reverts        []bundle.Unit // the distribution's, restarted once their files are removed
	reloads        map[bundle.Manager]bool
	actions        []unitAction
	secrets        []secretOp
	secretRemovals []secretOp
	triggers       [][]string

	// restarts are the units the apply owes a restart, those restarted along
	// with the unit they're part of included.
	restarts []bundle.Unit
}

// plan compares one bundle with the host. claimed holds what every bundle of
// the exchange declares, so a file or unit moving to another scope isn't
// removed by the scope it left.
func (a *Agent) plan(ctx context.Context, res *wire.Resolved, m *wire.Manifest, claimed claims) (*plan, error) {
	p := &plan{report: wire.Report{Scope: res.Scope}, reloads: map[bundle.Manager]bool{}}
	change := func(c wire.Change) { p.report.Changes = append(p.report.Changes, c) }

	for _, u := range res.Users {
		op := userOp{user: u}
		uid, gid, ok, err := a.System.LookupUser(u.Name)
		switch {
		case err != nil:
			return nil, fmt.Errorf("user %s: %w", u.Name, err)
		case !ok:
			op.create = true
			change(wire.Change{Kind: wire.Create, Path: "user " + u.Name, Reason: fmt.Sprintf("uid %d", u.UID)})
		case uid != u.UID || gid != u.GID:
			return nil, fmt.Errorf("user %s exists with uid %d and gid %d, want %d and %d", u.Name, uid, gid, u.UID, u.GID)
		}
		if u.Linger {
			if _, err := os.Stat(a.path(filepath.Join(lingerDir, u.Name))); errors.Is(err, fs.ErrNotExist) {
				op.linger = true
				if !op.create {
					change(wire.Change{Kind: wire.Update, Path: "user " + u.Name, Reason: "enable lingering"})
				}
			}
		}
		if op.create || op.linger {
			p.users = append(p.users, op)
		}
	}

	owners := ownerLookup(res.Users)
	for _, d := range res.Dirs {
		uid, gid, err := owners(d.Owner)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Path, err)
		}
		st, err := a.stat(d.Path)
		if err != nil {
			return nil, err
		}
		op := dirOp{dir: d, uid: uid, gid: gid}
		switch {
		case !st.Exists:
			op.create = true
			change(wire.Change{Kind: wire.Create, Path: d.Path, Reason: "directory"})
		case st.Mode.Perm() != d.Mode.Perm() || st.uid != uid || st.gid != gid:
			change(wire.Change{Kind: wire.Update, Path: d.Path, Reason: attrsReason(st, d.Owner, uid, gid, d.Mode)})
		default:
			continue
		}
		p.dirs = append(p.dirs, op)
	}

	interfaces := map[string]bool{}
	for _, f := range res.Files {
		for _, name := range f.Interfaces {
			interfaces[name] = true
		}
	}
	changedUnits := map[string]bool{}
	for _, f := range res.Files {
		uid, gid, err := owners(f.Owner)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		st, err := a.stat(f.Path)
		if err != nil {
			return nil, err
		}
		prev, managed := wire.ManifestFile{}, false
		if m != nil {
			prev, managed = m.Files[f.Path]
		}

		op := fileOp{file: f, uid: uid, gid: gid}
		c := wire.Change{Path: f.Path}
		switch {
		case !st.Exists && managed:
			op.write, c.Kind, c.Reason = true, wire.Restore, "missing"
		case !st.Exists:
			op.write, c.Kind = true, wire.Create
		case st.SHA256 != f.SHA256:
			op.write, c.Kind, c.Reason = true, wire.Update, "content"
			if managed && st.SHA256 != prev.SHA256 {
				c.Reason = "content, modified on host"
			}
			switch {
			case !f.Sensitive && prev.Redacted == "":
				c.Old = a.readSmallText(f.Path)
			case managed && st.SHA256 == prev.SHA256 && prev.Redacted != "":
				// Never read from disk: it holds the secrets, even when the
				// new version has none.
				c.Old = []byte(prev.Redacted)
			}
		case st.Mode.Perm() != f.Mode.Perm() || st.uid != uid || st.gid != gid:
			op.attrs, c.Kind, c.Reason = true, wire.Update, attrsReason(st, f.Owner, uid, gid, f.Mode)
		case !managed || prev.Scope != res.Scope:
			c.Kind = wire.Adopt
		case !sameEntry(prev, manifestFile(f, res.Scope)):
			c.Kind = wire.Record
		default:
			continue
		}
		change(c)
		if op.write || op.attrs {
			p.files = append(p.files, op)
			if f.Unit != "" {
				changedUnits[f.Unit] = true
			}
		}
		if op.write && f.Reloads != nil {
			p.reloads[*f.Reloads] = true
		}
		if op.write && managed {
			r, err := a.staleVLANs(f.Path, interfaces)
			if err != nil {
				return nil, err
			}
			if r != nil {
				// Its reload is the file's trigger.
				p.addVLANRemoval(*r)
				continue
			}
		}
		if op.write && len(f.Trigger) > 0 && !slices.ContainsFunc(p.triggers, func(t []string) bool { return slices.Equal(t, f.Trigger) }) {
			p.triggers = append(p.triggers, f.Trigger)
		}
	}

	created := map[string]bool{}
	for _, op := range p.users {
		created[op.user.Name] = op.create
	}
	for _, s := range res.Secrets {
		op, write, err := a.planSecret(ctx, res, s, created[s.User])
		if err != nil {
			return nil, err
		}
		if write == "" {
			continue
		}
		change(wire.Change{Kind: write, Path: "podman secret " + s.User + "/" + s.Name})
		p.secrets = append(p.secrets, op)
		if s.Unit != "" {
			changedUnits[s.Unit] = true
		}
	}

	// A user's secrets all come from the bundle declaring it, so the ones it
	// no longer declares go. Only lingering users have the runtime directory
	// podman needs; one the apply creates or starts lingering has none to
	// remove.
	declared := map[string]bool{}
	for _, s := range res.Secrets {
		declared[s.User+"/"+s.Name] = true
	}
	for _, u := range res.Users {
		if !u.Linger || slices.ContainsFunc(p.users, func(op userOp) bool { return op.user.Name == u.Name }) {
			continue
		}
		stale, err := a.staleSecrets(ctx, u, declared)
		if err != nil {
			return nil, err
		}
		for _, name := range stale {
			change(wire.Change{Kind: wire.Remove, Path: "podman secret " + u.Name + "/" + name})
			p.secretRemovals = append(p.secretRemovals, secretOp{secret: wire.ResolvedSecret{User: u.Name, Name: name}, user: u})
		}
	}

	if m != nil {
		for _, u := range m.Units {
			if u.Scope == res.Scope && !claimed.units[unitKey(u.Unit)] {
				if foreignUnit(u.Unit, m) {
					p.reverts = append(p.reverts, u.Unit)
					p.report.Actions = append(p.report.Actions, wire.Action{Unit: u.Name, Verb: "restart"})
					continue
				}
				p.stops = append(p.stops, u.Unit)
				p.report.Actions = append(p.report.Actions, wire.Action{Unit: u.Name, Verb: "stop"})
				if u.Enable {
					p.report.Actions = append(p.report.Actions, wire.Action{Unit: u.Name, Verb: "disable"})
				}
			}
		}
		var gone []string
		for path, mf := range m.Files {
			if mf.Scope == res.Scope && !claimed.files[path] {
				gone = append(gone, path)
			}
		}
		sort.Strings(gone)
		for _, path := range gone {
			mf := m.Files[path]
			reload, err := a.profileReload(path)
			if err != nil {
				return nil, err
			}
			r := removal{path: path, empty: reload != nil, reload: reload, rule: actionRule(path)}
			switch {
			case path == renderRule:
				r.reload = renderReload
			case isActionRule(path):
				r.reload = polkitReload
			}
			p.removals = append(p.removals, r)
			vlans, err := a.staleVLANs(path, interfaces)
			if err != nil {
				return nil, err
			}
			if vlans != nil {
				p.addVLANRemoval(*vlans)
			}
			c := wire.Change{Kind: wire.Remove, Path: path}
			if r.empty {
				c.Reason = "emptied"
				if mf.Unit != "" {
					changedUnits[mf.Unit] = true
				}
			}
			if r.reload != nil {
				p.report.Actions = append(p.report.Actions, wire.Action{Unit: strings.Join(r.reload, " "), Verb: "run"})
			}
			change(c)
			if mf.Reloads != nil {
				p.reloads[*mf.Reloads] = true
			}
		}
	}

	for _, r := range p.vlanRemovals {
		p.report.Actions = append(p.report.Actions, wire.Action{Unit: strings.Join(r.reload, " "), Verb: "run"})
		for _, name := range r.interfaces {
			p.report.Actions = append(p.report.Actions, wire.Action{Unit: strings.Join(deleteInterface(name), " "), Verb: "run"})
		}
	}

	for _, name := range res.RemoveUsers {
		op, ok, err := a.planUserRemoval(name, res.Scope, m)
		if err != nil {
			return nil, err
		}
		if ok {
			p.userRemovals = append(p.userRemovals, op)
			change(wire.Change{Kind: wire.Remove, Path: "user " + name, Reason: fmt.Sprintf("uid %d, with its home", op.uid)})
		}
	}

	for _, t := range p.triggers {
		p.report.Actions = append(p.report.Actions, wire.Action{Unit: strings.Join(t, " "), Verb: "run"})
	}
	// An earlier apply may have ended before its restarts, or even before the
	// reloads they need.
	if m != nil {
		for _, u := range res.Units {
			if _, owed := m.Restarts[unitKey(u)]; owed && u.OnChange == bundle.Restart {
				changedUnits[u.Name] = true
				p.reloads[u.Manager] = true
			}
		}
	}
	for _, u := range res.Units {
		if (u.Main || u.PartOf != "") && res.HoldMain {
			continue
		}
		verb := "start"
		if changedUnits[u.Name] && u.OnChange == bundle.Restart {
			verb = "restart"
			p.restarts = append(p.restarts, u)
		}
		// Starting or restarting PartOf does this unit's too.
		if u.PartOf != "" && (verb != "restart" || changedUnits[u.PartOf]) {
			continue
		}
		p.actions = append(p.actions, unitAction{u, verb})
		p.report.Actions = append(p.report.Actions, wire.Action{Unit: u.Name, Verb: verb})
	}
	return p, nil
}

// appArmorDir holds the host's AppArmor profiles, and their local rules in its
// local directory.
const appArmorDir = "/etc/apparmor.d"

// profileReload returns the command reloading the AppArmor profile that p, a
// file to remove, holds local rules for: the kernel enforces them until then.
// The profile may include p unconditionally, so p has to stay, empty. It
// returns nil if p isn't such a file or its profile is gone.
func (a *Agent) profileReload(p string) ([]string, error) {
	dir, name := path.Split(p)
	if dir != appArmorDir+"/local/" {
		return nil, nil
	}
	profile := path.Join(appArmorDir, name)
	st, err := a.stat(profile)
	if err != nil || !st.Exists {
		return nil, err
	}
	return []string{"apparmor_parser", "-r", profile}, nil
}

// renderRule is the udev rule gpu.udev writes, recognized by its path since
// the manifest doesn't record triggers.
const renderRule = "/etc/udev/rules.d/70-hl-render.rules"

// renderReload is gpu.udev's trigger. Run once renderRule is deleted, it has
// udev give the render nodes present the distribution's mode again.
var renderReload = []string{"sh", "-c", "udevadm control --reload && udevadm trigger --subsystem-match=drm --action=change"}

// foreignUnit reports whether u, a unit of m, belongs to the distribution, which
// ran it before hl: a system unit hl neither enabled nor wrote a unit file for.
// Once no bundle declares it, it keeps running, without hl's settings. Every
// version's manifest tells, as it records both.
func foreignUnit(u bundle.Unit, m *wire.Manifest) bool {
	if u.Manager != (bundle.Manager{Init: bundle.Systemd}) || u.Enable {
		return false
	}
	// Only files systemd reads have it reload. Not all name their unit, and a
	// quadlet's path differs from its unit's name.
	for p, mf := range m.Files {
		if mf.Reloads != nil && *mf.Reloads == u.Manager && (mf.Unit == u.Name || path.Base(p) == u.Name) {
			return false
		}
	}
	return true
}

// actionRules and actionUnits start the paths of the polkit rules letting hlet
// start a unit, and of those units, which modules/hlet writes: the rest of
// both names is <action>@<service>, or restart@<service>:<container>, then an
// extension.
const (
	actionRules = "/etc/polkit-1/rules.d/50-hl-"
	actionUnits = "/etc/systemd/system/hl-"
)

func isActionRule(p string) bool { return strings.HasPrefix(p, actionRules) }

// actionRule returns the path of the rule letting hlet start the unit whose
// file is p, or "" if p isn't such a unit's. The rule sorts before the unit, so
// it's removed first.
func actionRule(p string) string {
	name, ok := strings.CutPrefix(p, actionUnits)
	if !ok || !strings.Contains(name, "@") {
		return ""
	}
	return actionRules + strings.TrimSuffix(name, ".service") + ".rules"
}

// polkitReload has polkit forget a rule just deleted, before its unit's file
// goes: once that's gone, the rule would let hlet create a root unit of that
// name with a command of its own. polkit notices deleted rules by itself, but
// only some time later. D-Bus starts it again when it's next asked, however
// often it's stopped, where restarts are rate limited. systemctl exits 5
// when polkit isn't installed.
var polkitReload = []string{"sh", "-c", "systemctl stop polkit.service || [ $? -eq 5 ]"}

// markFailedStarts gives a dry run's starts of failed units a reason, so a
// plan changing nothing else still has the apply start them: one whose
// start failed, waiting for something that came up since, stays failed
// otherwise. An apply starts every unit anyway, without asking. Each manager
// is asked once; one failing to answer marks none of its units.
func (a *Agent) markFailedStarts(ctx context.Context, p *plan) {
	var managers []bundle.Manager
	units := map[bundle.Manager][]string{}
	for _, act := range p.actions {
		if act.verb != "start" {
			continue
		}
		m := act.unit.Manager
		if _, ok := units[m]; !ok {
			managers = append(managers, m)
		}
		units[m] = append(units[m], act.unit.Name)
	}
	failed := map[bundle.Manager]map[string]bool{}
	for _, m := range managers {
		us, err := a.managerStatus(ctx, m, units[m])
		if err != nil {
			clog.FromContext(ctx).Debug("no unit states to plan starts with", "error", err)
			continue
		}
		failed[m] = map[string]bool{}
		for _, u := range us {
			failed[m][u.Name] = u.Active == "failed"
		}
	}
	for i, act := range p.report.Actions {
		if act.Verb != "start" {
			continue
		}
		for _, ua := range p.actions {
			if ua.unit.Name == act.Unit && ua.verb == "start" && failed[ua.unit.Manager][act.Unit] {
				p.report.Actions[i].Reason = "failed"
			}
		}
	}
}

func manifestFile(f wire.ResolvedFile, scope string) wire.ManifestFile {
	return wire.ManifestFile{SHA256: f.SHA256, Owner: f.Owner, Mode: f.Mode, Unit: f.Unit, Reloads: f.Reloads, Scope: scope, Redacted: f.Redacted}
}

// sameEntry compares manifest entries by value. That includes their redacted
// contents, which change alone when a literal becomes a secret of the same
// value: later plans hide the secret only once the manifest has the new ones.
func sameEntry(a, b wire.ManifestFile) bool {
	ra, rb := a.Reloads, b.Reloads
	a.Reloads, b.Reloads = nil, nil
	return a == b && (ra == nil) == (rb == nil) && (ra == nil || *ra == *rb)
}

// ownerLookup resolves "user:group" to ids, using the bundle's users first:
// they don't exist yet when an apply creating them is planned. Either side may
// be one of them, as in root:<user>.
func ownerLookup(users []bundle.User) func(string) (int, int, error) {
	return func(owner string) (int, int, error) {
		u, g, ok := strings.Cut(owner, ":")
		if !ok {
			return lookupOwner(owner)
		}
		for _, bu := range users {
			if bu.Name == u {
				u = strconv.Itoa(bu.UID)
			}
			if bu.Name == g {
				g = strconv.Itoa(bu.GID)
			}
		}
		return lookupOwner(u + ":" + g)
	}
}

func attrsReason(st diskState, owner string, uid, gid int, mode bundle.Mode) string {
	var r string
	if st.Mode.Perm() != mode.Perm() {
		r = fmt.Sprintf("mode %s → %s", st.Mode, mode)
	}
	if uid != st.uid || gid != st.gid {
		if r != "" {
			r += ", "
		}
		r += fmt.Sprintf("owner %s → %s", st.Owner, owner)
	}
	return r
}

// readSmallText returns a file's contents if it's small text, for a diff.
func (a *Agent) readSmallText(p string) []byte {
	var b []byte
	err := a.at(p, false, func(d dirFS, rel string) error {
		f, fi, err := openRegular(d, rel)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi.Size() > maxDiff {
			return nil
		}
		b, err = io.ReadAll(io.LimitReader(f, maxDiff))
		return err
	})
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	return b
}

// claims is what the bundles of one exchange declare.
type claims struct {
	files map[string]bool
	units map[string]bool
}

// unitKey identifies a unit across managers: every service's user manager
// runs its own podman-auto-update.timer.
func unitKey(u bundle.Unit) string {
	return fmt.Sprintf("%s/%s/%s", u.Manager.Init, u.Manager.User, u.Name)
}

// claim checks that no two bundles share a scope, a user or a path, and
// returns what they declare.
func claim(bundles []*wire.Resolved) (claims, error) {
	c := claims{files: map[string]bool{}, units: map[string]bool{}}
	scopes := map[string]bool{}
	users := map[string]string{}
	paths := map[string]string{}
	for _, res := range bundles {
		if scopes[res.Scope] {
			return c, fmt.Errorf("scope %s is sent twice", res.Scope)
		}
		if len(res.RemoveUsers) > 0 && !res.Empty() {
			return c, fmt.Errorf("scope %s removes users but isn't empty", res.Scope)
		}
		scopes[res.Scope] = true
		for _, u := range res.Users {
			if other, ok := users[u.Name]; ok {
				return c, fmt.Errorf("user %s is in both %s and %s", u.Name, other, res.Scope)
			}
			users[u.Name] = res.Scope
		}
		for _, f := range res.Files {
			if other, ok := paths[f.Path]; ok {
				return c, fmt.Errorf("%s is in both %s and %s", f.Path, other, res.Scope)
			}
			paths[f.Path] = res.Scope
			c.files[f.Path] = true
		}
		for _, u := range res.Units {
			c.units[unitKey(u)] = true
		}
	}
	for _, res := range bundles {
		for _, name := range res.RemoveUsers {
			if other, ok := users[name]; ok {
				return c, fmt.Errorf("user %s is removed by %s but declared by %s", name, res.Scope, other)
			}
		}
	}
	return c, nil
}

// Reconcile brings the host in line with bundles, in one pass under one
// lock, and returns a report per bundle. Every bundle is planned before
// anything changes; files are written for all of them, each manager is
// reloaded once, then the host layer's units run, then every service's
// concurrently. With dryRun, it only reports what it would do and reads no
// blobs.
func (a *Agent) Reconcile(ctx context.Context, bundles []*wire.Resolved, blobs Blobs, dryRun bool) ([]*wire.Report, error) {
	c, err := claim(bundles)
	if err != nil {
		return nil, err
	}
	unlock, err := a.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	if slices.ContainsFunc(bundles, func(res *wire.Resolved) bool { return res.PackagesOnly }) {
		return a.reconcilePackages(ctx, bundles, dryRun)
	}

	m, err := a.Manifest()
	if err != nil {
		return nil, err
	}
	plans := make([]*plan, len(bundles))
	reports := make([]*wire.Report, len(bundles))
	for i, res := range bundles {
		p, err := a.plan(ctx, res, m, c)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", res.Scope, err)
		}
		p.report.DryRun = dryRun
		if dryRun {
			a.markFailedStarts(ctx, p)
		}
		plans[i], reports[i] = p, &p.report
	}
	if err := a.planPackages(ctx, bundles, plans); err != nil {
		return nil, fmt.Errorf("packages: %w", err)
	}
	// Required programs are checked before anything changes, but those a
	// planned package installs, checked once installed.
	pending := map[string]bool{}
	for _, p := range plans {
		for _, pkg := range p.packages {
			pending[pkg] = true
		}
	}
	if err := a.checkRequires(ctx, bundles, pending); err != nil {
		return nil, err
	}
	if dryRun {
		return reports, nil
	}
	log := clog.FromContext(ctx)

	// Packages come first: units and triggers may run their programs. Those
	// installed into a new snapshot stop the apply until the host reboots.
	var packages []string
	for _, p := range plans {
		packages = append(packages, p.packages...)
	}
	if len(packages) > 0 {
		if err := a.installPackages(ctx, bundles[0].Platform.Packages, packages); err != nil {
			return nil, fmt.Errorf("packages: %w", err)
		}
		if err := a.checkRequires(ctx, bundles, nil); err != nil {
			return nil, err
		}
	}

	var files []fileOp
	var secretSHAs []string
	for _, p := range plans {
		for _, op := range p.secrets {
			secretSHAs = append(secretSHAs, op.secret.SHA256)
		}
		for _, op := range p.users {
			if err := a.applyUser(ctx, op); err != nil {
				return nil, fmt.Errorf("user %s: %w", op.user.Name, err)
			}
		}
		for _, d := range p.dirs {
			if err := a.applyDir(d); err != nil {
				return nil, fmt.Errorf("%s: %w", d.dir.Path, err)
			}
		}
		files = append(files, p.files...)
	}

	// Blobs arrive in one stream for every bundle: nothing is replaced unless
	// all of them arrived.
	values, err := a.stage(files, secretSHAs, blobs)
	if err != nil {
		return nil, err
	}
	// Once the files are replaced, a later plan no longer sees which units
	// they change, so those are recorded first.
	if m, err = a.oweRestarts(m, plans); err != nil {
		return nil, err
	}
	for _, op := range files {
		if err := a.at(op.file.Path, false, func(d dirFS, target string) error {
			src := target
			if op.write {
				src = target + tmpSuffix
			}
			if err := d.Chmod(src, op.file.Mode.Perm()); err != nil {
				return err
			}
			if err := d.Lchown(src, op.uid, op.gid); err != nil {
				return err
			}
			if op.write {
				return d.Rename(src, target)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("%s: %w", op.file.Path, err)
		}
		log.Info("wrote", "path", op.file.Path)
	}

	var errs []error
	reloads := map[bundle.Manager]bool{}
	// Rules that may still be in effect, and the units they allow, stay in the
	// manifest for the next apply to remove.
	kept := map[string]bool{}
	for _, p := range plans {
		for _, u := range p.stops {
			if err := a.run(ctx, u, "stop"); err != nil {
				errs = append(errs, err)
			}
			// Disabling needs the unit's file, which is removed next; it
			// would otherwise leave the unit's symlinks behind.
			if u.Enable {
				if err := a.run(ctx, u, "disable"); err != nil {
					errs = append(errs, err)
				}
			}
		}
		undeleted := map[string]bool{} // units a file of which couldn't be deleted
		for _, r := range p.removals {
			if kept[r.rule] {
				kept[r.path] = true
				continue
			}
			if r.empty {
				if err := a.empty(r.path); err != nil {
					errs = append(errs, fmt.Errorf("emptying %s: %w", r.path, err))
					continue
				}
				log.Info("emptied", "path", r.path)
			} else {
				if err := a.at(r.path, false, func(d dirFS, rel string) error { return d.Remove(rel) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
					kept[r.path] = isActionRule(r.path)
					undeleted[m.Files[r.path].Unit] = true
					continue
				}
				log.Info("removed", "path", r.path)
			}
			// Reloading here, not with the triggers, keeps an early return
			// from skipping it: the next apply wouldn't retry it.
			if r.reload != nil {
				if err := a.System.Run(ctx, r.reload[0], r.reload[1:]...); err != nil {
					errs = append(errs, err)
					kept[r.path] = isActionRule(r.path)
				}
			}
		}
		// Here for the same reason. Restarting with the file still there
		// wouldn't bring the distribution's settings back.
		for _, u := range p.reverts {
			if undeleted[u.Name] {
				continue
			}
			if err := a.run(ctx, u, "restart"); err != nil {
				errs = append(errs, err)
			}
		}
		// Here for the same reason, and once every file is gone.
		for _, r := range p.vlanRemovals {
			if err := a.removeVLANs(ctx, r); err != nil {
				errs = append(errs, err)
			}
		}
		for _, op := range p.secrets {
			if err := a.applySecret(ctx, op, values[op.secret.SHA256]); err != nil {
				errs = append(errs, err)
			}
		}
		maps.Copy(reloads, p.reloads)
	}

	// The manifest records the files before units run, so a failing unit
	// doesn't leave written files unaccounted for.
	next := a.nextManifest(m, bundles)
	for p, keep := range kept {
		if keep {
			next.Files[p] = m.Files[p]
		}
	}
	// A user to remove may be known only by the files its scope loses here.
	for _, p := range plans {
		for _, op := range p.userRemovals {
			next.Users[op.name] = p.report.Scope
		}
	}
	if err := a.writeManifest(next); err != nil {
		return nil, err
	}

	mgrs := make([]bundle.Manager, 0, len(reloads))
	for mgr := range reloads {
		mgrs = append(mgrs, mgr)
	}
	sort.Slice(mgrs, func(i, j int) bool {
		if mgrs[i].Init != mgrs[j].Init {
			return mgrs[i].Init < mgrs[j].Init
		}
		return mgrs[i].User < mgrs[j].User
	})
	// The system manager reloads first, on its own; each user manager is a
	// process of its own, so they reload concurrently.
	reloadErrs := make([]error, len(mgrs))
	var reloading sync.WaitGroup
	for i, mgr := range mgrs {
		reload := func() {
			d, err := a.driver(mgr.Init)
			if err == nil {
				err = d.Reload(ctx, mgr)
			}
			if err != nil {
				reloadErrs[i] = fmt.Errorf("reloading %s manager %q: %w", mgr.Init, mgr.User, err)
			}
		}
		if mgr.User == "" {
			reload()
			continue
		}
		reloading.Go(reload)
	}
	reloading.Wait()
	errs = append(errs, reloadErrs...)
	notReloaded := map[bundle.Manager]bool{}
	for i, mgr := range mgrs {
		notReloaded[mgr] = reloadErrs[i] != nil
	}

	// The host's own quadlet generator checks the bundles' users' units
	// before any of them starts, every apply: units it failed on stay
	// written.
	var users []bundle.User
	for _, res := range bundles {
		users = append(users, res.Users...)
	}
	if err := a.checkQuadlets(ctx, users); err != nil {
		return reports, errors.Join(append(errs, err)...)
	}

	// Users go once their units are stopped and their managers reloaded.
	var removedUsers bool
	for _, p := range plans {
		for _, op := range p.userRemovals {
			if err := a.removeUser(ctx, op); err != nil {
				errs = append(errs, fmt.Errorf("removing user %s: %w", op.name, err))
				continue
			}
			delete(next.Users, op.name)
			removedUsers = true
		}
	}
	// A user that failed to go stays recorded, so removing it can be retried.
	if removedUsers {
		if err := a.writeManifest(next); err != nil {
			errs = append(errs, err)
		}
	}

	// Triggers run once the files they follow are in place, before units.
	for _, p := range plans {
		for _, t := range p.triggers {
			if err := a.System.Run(ctx, t[0], t[1:]...); err != nil {
				errs = append(errs, err)
			}
		}
	}

	var clearing sync.Mutex
	restarted := func(u bundle.Unit) error {
		// It may have restarted from its old unit file.
		if notReloaded[u.Manager] {
			return nil
		}
		clearing.Lock()
		defer clearing.Unlock()
		return a.clearRestart(next, u)
	}

	// The host layer's units run first, so they're up before any service's.
	// Services don't depend on each other: their units run concurrently, each
	// service's in order.
	unitErrs := make([]error, len(plans))
	for i, p := range plans {
		if p.report.Scope == wire.ScopeHost {
			unitErrs[i] = a.runUnits(ctx, p, restarted)
		}
	}
	var wg sync.WaitGroup
	for i, p := range plans {
		if p.report.Scope != wire.ScopeHost {
			wg.Go(func() { unitErrs[i] = a.runUnits(ctx, p, restarted) })
		}
	}
	wg.Wait()

	// Secrets go once the restarted pods' containers no longer use them.
	for _, p := range plans {
		for _, op := range p.secretRemovals {
			if err := a.removeSecret(ctx, op); err != nil {
				errs = append(errs, err)
			}
		}
	}
	// Units generate their keys when they first start.
	if err := a.reportPublicKeys(bundles, reports); err != nil {
		errs = append(errs, err)
	}
	return reports, errors.Join(append(errs, unitErrs...)...)
}

// oweRestarts adds the units the plans restart to the manifest on disk, and
// returns it. Before the first apply, that's a manifest with nothing else.
func (a *Agent) oweRestarts(m *wire.Manifest, plans []*plan) (*wire.Manifest, error) {
	next := wire.Manifest{Version: wire.ManifestVersion, Files: map[string]wire.ManifestFile{}}
	if m != nil {
		next = *m
	}
	owed := map[string]string{}
	maps.Copy(owed, next.Restarts)
	for _, p := range plans {
		for _, u := range p.restarts {
			owed[unitKey(u)] = p.report.Scope
		}
	}
	if maps.Equal(owed, next.Restarts) {
		return m, nil
	}
	next.Restarts = owed
	return &next, a.writeManifest(&next)
}

// clearRestart records that u restarted, and with it the units part of it.
func (a *Agent) clearRestart(m *wire.Manifest, u bundle.Unit) error {
	owed := len(m.Restarts)
	delete(m.Restarts, unitKey(u))
	for _, o := range m.Units {
		if o.PartOf == u.Name && o.Manager == u.Manager {
			delete(m.Restarts, unitKey(o.Unit))
		}
	}
	if len(m.Restarts) == owed {
		return nil
	}
	return a.writeManifest(m)
}

// runUnits runs the plan's unit actions in order, calling restarted after each
// restart that succeeds.
func (a *Agent) runUnits(ctx context.Context, p *plan, restarted func(bundle.Unit) error) error {
	var errs []error
	for _, act := range p.actions {
		u := act.unit
		err := a.run(ctx, u, act.verb)
		if err != nil && u.IgnoreFailure {
			clog.FromContext(ctx).Warn("ignoring failure", "unit", u.Name, "error", err)
			continue
		}
		if err == nil && act.verb == "restart" {
			err = restarted(u)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Agent) driver(i bundle.Init) (Driver, error) {
	d, ok := a.Drivers[i]
	if !ok {
		return nil, fmt.Errorf("no driver for %s", i)
	}
	return d, nil
}

// run runs verb, first enabling the unit when it asks for it and verb starts
// it.
func (a *Agent) run(ctx context.Context, u bundle.Unit, verb string) error {
	d, err := a.driver(u.Manager.Init)
	if err != nil {
		return fmt.Errorf("%s: %w", u.Name, err)
	}
	if u.Enable && (verb == "start" || verb == "restart") {
		if err := d.Run(ctx, u, "enable"); err != nil {
			return fmt.Errorf("%s enable: %w", u.Name, err)
		}
	}
	if err := a.runSettled(ctx, d, u, verb); err != nil {
		return fmt.Errorf("%s %s: %w", u.Name, verb, err)
	}
	return nil
}

// nextManifest replaces the entries of each bundle's scope with the bundle's
// and keeps every other scope's. An empty bundle's scope is forgotten, but
// not its users: they're recorded until they're removed. A restart owed stays
// until its unit restarts or leaves its bundle.
func (a *Agent) nextManifest(prev *wire.Manifest, bundles []*wire.Resolved) *wire.Manifest {
	m := &wire.Manifest{
		Version:     wire.ManifestVersion,
		AgentSHA256: a.SHA256,
		Applied:     time.Now().UTC(),
		Files:       map[string]wire.ManifestFile{},
		Scopes:      map[string]time.Time{},
		Users:       map[string]string{},
		Restarts:    map[string]string{},
	}
	sent := map[string]bool{}
	for _, res := range bundles {
		sent[res.Scope] = true
	}
	if prev != nil {
		maps.Copy(m.Scopes, prev.Scopes)
		maps.Copy(m.Users, prev.Users)
		for p, f := range prev.Files {
			if !sent[f.Scope] {
				m.Files[p] = f
			}
		}
		for _, u := range prev.Units {
			if !sent[u.Scope] {
				m.Units = append(m.Units, u)
			}
		}
		for key, scope := range prev.Restarts {
			if !sent[scope] {
				m.Restarts[key] = scope
			}
		}
	}
	for _, res := range bundles {
		for _, f := range res.Files {
			m.Files[f.Path] = manifestFile(f, res.Scope)
		}
		for _, u := range res.Units {
			m.Units = append(m.Units, wire.ManifestUnit{Unit: u, Scope: res.Scope})
			if prev != nil {
				if _, owed := prev.Restarts[unitKey(u)]; owed {
					m.Restarts[unitKey(u)] = res.Scope
				}
			}
		}
		for _, u := range res.Users {
			m.Users[u.Name] = res.Scope
		}
		if res.Empty() {
			delete(m.Scopes, res.Scope)
		} else {
			m.Scopes[res.Scope] = m.Applied
		}
	}
	return m
}

// applyDir creates or fixes a directory. Missing parents are created 0755 with
// the directory's owner, so a service's ~/.local/share/containers doesn't end
// up owned by root.
func (a *Agent) applyDir(op dirOp) error {
	return a.at(op.dir.Path, op.create, func(d dirFS, rel string) error {
		if op.create {
			if err := mkdirAllAs(d, filepath.Dir(rel), op.uid, op.gid); err != nil {
				return err
			}
			if err := d.Mkdir(rel, op.dir.Mode.Perm()); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
		if err := d.Chmod(rel, op.dir.Mode.Perm()); err != nil {
			return err
		}
		return d.Lchown(rel, op.uid, op.gid)
	})
}

const tmpSuffix = ".hl-tmp"

// maxSecret bounds the size of a podman secret's value, which is held in
// memory.
const maxSecret = 1 << 20

// stage writes every blob the files need to a temp file next to its target,
// checking its hash, so nothing is replaced unless every file arrived. It
// returns the values of the podman secrets named by secrets.
func (a *Agent) stage(ops []fileOp, secrets []string, blobs Blobs) (values map[string][]byte, err error) {
	want := map[string][]string{}
	for _, op := range ops {
		if op.write {
			want[op.file.SHA256] = append(want[op.file.SHA256], op.file.Path+tmpSuffix)
		}
	}
	values = map[string][]byte{}
	wantValue := map[string]bool{}
	for _, sha := range secrets {
		wantValue[sha] = true
	}
	var staged []string
	defer func() {
		if err != nil {
			for _, p := range staged {
				a.at(p, false, func(d dirFS, rel string) error { return d.Remove(rel) })
			}
		}
	}()

	for len(want)+len(wantValue) > 0 {
		sha, r, err := blobs.Next()
		if errors.Is(err, io.EOF) {
			var missing []string
			for s := range want {
				missing = append(missing, s)
			}
			for s := range wantValue {
				if _, ok := want[s]; !ok {
					missing = append(missing, s)
				}
			}
			sort.Strings(missing)
			return nil, fmt.Errorf("missing blobs %v", missing)
		}
		if err != nil {
			return nil, err
		}
		if wantValue[sha] {
			delete(wantValue, sha)
			b, err := io.ReadAll(io.LimitReader(r, maxSecret+1))
			if err != nil {
				return nil, err
			}
			h := sha256.Sum256(b)
			if len(b) > maxSecret || hex.EncodeToString(h[:]) != sha {
				return nil, fmt.Errorf("podman secret: received a value that isn't %s", sha)
			}
			values[sha] = b
			r = bytes.NewReader(b)
		}
		targets, ok := want[sha]
		if !ok {
			continue
		}
		delete(want, sha)

		first := targets[0]
		staged = append(staged, first)
		if err := a.writeChecked(first, r, sha); err != nil {
			return nil, fmt.Errorf("%s: %w", strings.TrimSuffix(first, tmpSuffix), err)
		}
		for _, t := range targets[1:] {
			staged = append(staged, t)
			if err := a.copyFile(first, t); err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

// create creates a file to stage, mode 0600, with its missing parents. A file
// left there by an earlier apply is removed first; one appearing after that,
// such as a user's symlink, fails it.
func (a *Agent) create(p string) (*os.File, error) {
	var f *os.File
	err := a.at(p, true, func(d dirFS, rel string) error {
		if err := mkdirAllAs(d, filepath.Dir(rel), -1, -1); err != nil {
			return err
		}
		if err := d.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var err error
		f, err = d.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		return err
	})
	return f, err
}

// empty replaces p with an empty file, mode 0644, owned by the agent's user:
// root on a host.
func (a *Agent) empty(p string) error {
	f, err := a.create(p + tmpSuffix)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return a.at(p, false, func(d dirFS, rel string) error {
		tmp := rel + tmpSuffix
		if err := d.Chmod(tmp, 0o644); err != nil {
			return err
		}
		if err := d.Lchown(tmp, os.Getuid(), os.Getgid()); err != nil {
			return err
		}
		return d.Rename(tmp, rel)
	})
}

func (a *Agent) writeChecked(dest string, r io.Reader, sha string) error {
	f, err := a.create(dest)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		return fmt.Errorf("received sha256 %s, want %s", got, sha)
	}
	return nil
}

func (a *Agent) copyFile(src, dest string) error {
	var in *os.File
	if err := a.at(src, false, func(d dirFS, rel string) error {
		var err error
		in, _, err = openRegular(d, rel)
		return err
	}); err != nil {
		return err
	}
	defer in.Close()
	out, err := a.create(dest)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
