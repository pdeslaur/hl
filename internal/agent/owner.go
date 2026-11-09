package agent

import (
	"fmt"
	"os/user"
	"strconv"
	"strings"
	"sync"
)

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
