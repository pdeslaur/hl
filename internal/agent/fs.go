package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// homes holds users' homes. A user owns its home and can replace anything
// below it with a symlink, so the agent, running as root, resolves a path
// below a home only through an os.Root on that home: no symlink leads it out.
// Paths elsewhere lie in directories root owns and resolve as usual.
const homes = "/home"

// dirFS is what the agent does to paths below a directory. *os.Root
// implements it, confined to its directory, and so does hostDir.
type dirFS interface {
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
	Lstat(name string) (fs.FileInfo, error)
	Stat(name string) (fs.FileInfo, error)
	Mkdir(name string, perm fs.FileMode) error
	Chmod(name string, mode fs.FileMode) error
	Lchown(name string, uid, gid int) error
	Rename(oldname, newname string) error
	Remove(name string) error
	Close() error
}

// hostDir resolves paths below a directory as usual, following symlinks.
type hostDir string

func (d hostDir) join(name string) string { return filepath.Join(string(d), name) }

func (d hostDir) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(d.join(name), flag, perm)
}
func (d hostDir) Lstat(name string) (fs.FileInfo, error)    { return os.Lstat(d.join(name)) }
func (d hostDir) Stat(name string) (fs.FileInfo, error)     { return os.Stat(d.join(name)) }
func (d hostDir) Mkdir(name string, perm fs.FileMode) error { return os.Mkdir(d.join(name), perm) }
func (d hostDir) Chmod(name string, mode fs.FileMode) error { return os.Chmod(d.join(name), mode) }
func (d hostDir) Lchown(name string, uid, gid int) error    { return os.Lchown(d.join(name), uid, gid) }
func (d hostDir) Rename(oldname, newname string) error {
	return os.Rename(d.join(oldname), d.join(newname))
}
func (d hostDir) Remove(name string) error { return os.Remove(d.join(name)) }
func (hostDir) Close() error               { return nil }

// splitHome returns the home p lies in, and p relative to it, "." for the
// home itself.
func splitHome(p string) (home, rel string, ok bool) {
	rest, ok := strings.CutPrefix(path.Clean(p), homes+"/")
	if !ok {
		return "", "", false
	}
	name, rel, _ := strings.Cut(rest, "/")
	if rel == "" {
		rel = "."
	}
	return homes + "/" + name, rel, true
}

// at runs fn on p, as a path relative to the directory resolving it: p's
// home, or the host's root. With create, a missing home is created first, as
// root's; without, fn isn't run and at returns an error wrapping
// fs.ErrNotExist.
func (a *Agent) at(p string, create bool, fn func(d dirFS, rel string) error) error {
	home, rel, ok := splitHome(p)
	if !ok {
		rel := strings.TrimPrefix(path.Clean(p), "/")
		if rel == "" {
			rel = "."
		}
		return fn(hostDir(a.Root), rel)
	}
	if create {
		// The parent of a home is root's: nothing in it is a user's symlink.
		if err := os.MkdirAll(a.path(home), 0o755); err != nil {
			return err
		}
	}
	r, err := os.OpenRoot(a.path(home))
	if err != nil {
		return err
	}
	defer r.Close()
	return fn(r, rel)
}

// openRegular opens a regular file for reading. It doesn't block on a FIFO
// and refuses anything but a regular file.
func openRegular(d dirFS, rel string) (*os.File, fs.FileInfo, error) {
	f, err := d.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s: not a regular file", rel)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// mkdirAllAs creates rel's missing directories, mode 0755, giving them to uid
// and gid; -1 keeps the agent's.
func mkdirAllAs(d dirFS, rel string, uid, gid int) error {
	if rel == "." {
		return nil
	}
	if _, err := d.Stat(rel); err == nil {
		return nil
	}
	if err := mkdirAllAs(d, filepath.Dir(rel), uid, gid); err != nil {
		return err
	}
	if err := d.Mkdir(rel, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	return d.Lchown(rel, uid, gid)
}

// lookupOwner resolves "user:group" to numeric ids. Either side may already
// be numeric.
func lookupOwner(owner string) (uid, gid int, err error) {
	u, g, ok := strings.Cut(owner, ":")
	if !ok {
		return 0, 0, fmt.Errorf("owner %q is not user:group", owner)
	}
	if uid, err = lookupID(u, func(n string) (string, error) {
		usr, err := user.Lookup(n)
		if err != nil {
			return "", err
		}
		return usr.Uid, nil
	}); err != nil {
		return 0, 0, err
	}
	if gid, err = lookupID(g, func(n string) (string, error) {
		grp, err := user.LookupGroup(n)
		if err != nil {
			return "", err
		}
		return grp.Gid, nil
	}); err != nil {
		return 0, 0, err
	}
	return uid, gid, nil
}

func lookupID(name string, lookup func(string) (string, error)) (int, error) {
	if id, err := strconv.Atoi(name); err == nil {
		return id, nil
	}
	s, err := lookup(name)
	if err != nil {
		// Minimal systems such as the JetKVM may lack /etc/group.
		if name == "root" {
			return 0, nil
		}
		return 0, err
	}
	return strconv.Atoi(s)
}

var ownerNames sync.Map // "uid:gid" → "user:group"

// ownerName formats ids as "user:group", using names where they resolve.
func ownerName(uid, gid int) string {
	key := fmt.Sprintf("%d:%d", uid, gid)
	if name, ok := ownerNames.Load(key); ok {
		return name.(string)
	}
	u, g := strconv.Itoa(uid), strconv.Itoa(gid)
	if usr, err := user.LookupId(u); err == nil {
		u = usr.Username
	}
	if grp, err := user.LookupGroupId(g); err == nil {
		g = grp.Name
	}
	name := u + ":" + g
	ownerNames.Store(key, name)
	return name
}
