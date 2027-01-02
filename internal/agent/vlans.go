package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// netplanVLANs and nmConnections are the file and the directory modules/network
// writes VLANs to, recognized by their paths since the manifest doesn't record
// what a file is for.
const (
	netplanVLANs  = "/etc/netplan/60-vlans.yaml"
	nmConnections = "/etc/NetworkManager/system-connections"
)

// netplanApply, which is also netplanVLANs' trigger, and nmReload have the
// network's manager forget the VLANs its files no longer name.
var (
	netplanApply = []string{"netplan", "apply"}
	nmReload     = []string{"nmcli", "connection", "reload"}
)

// vlanRE matches the names hl gives VLAN interfaces, <link>.<id>, and
// netplanVLANRE each VLAN's first lines in netplanVLANs, as hl has always
// written them: its name, id and link.
var (
	vlanRE        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*\.[1-9][0-9]{0,3}$`)
	netplanVLANRE = regexp.MustCompile(`(?m)^    (\S+):\n      id: (\d+)\n      link: (\S+)$`)
)

// vlanRemoval is VLAN interfaces an apply deletes once it ran reload.
type vlanRemoval struct {
	reload     []string
	interfaces []string
}

// addVLANRemoval adds r to the plan, in one removal per reload: several
// connection files may go at once.
func (p *plan) addVLANRemoval(r vlanRemoval) {
	for i, prev := range p.vlanRemovals {
		if slices.Equal(prev.reload, r.reload) {
			p.vlanRemovals[i].interfaces = append(prev.interfaces, r.interfaces...)
			return
		}
	}
	p.vlanRemovals = append(p.vlanRemovals, r)
}

// staleVLANs returns the removal of the VLAN interfaces that p, one of hl's
// files about to be replaced or deleted, names and declared, the interfaces of
// the bundle's files, doesn't. It returns nil if there are none.
func (a *Agent) staleVLANs(p string, declared map[string]bool) (*vlanRemoval, error) {
	var r vlanRemoval
	switch {
	case p == netplanVLANs:
		r.reload = netplanApply
		data, err := a.readFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, m := range netplanVLANRE.FindAllStringSubmatch(string(data), -1) {
			if name, id, link := m[1], m[2], m[3]; name == link+"."+id {
				r.interfaces = append(r.interfaces, name)
			}
		}
	case path.Dir(p) == nmConnections:
		r.reload = nmReload
		if name, ok := strings.CutSuffix(path.Base(p), ".nmconnection"); ok {
			r.interfaces = []string{name}
		}
	}
	r.interfaces = slices.DeleteFunc(r.interfaces, func(name string) bool { return declared[name] || !vlanRE.MatchString(name) })
	if len(r.interfaces) == 0 {
		return nil, nil
	}
	return &r, nil
}

func (a *Agent) readFile(p string) ([]byte, error) {
	var b []byte
	err := a.at(p, false, func(d dirFS, rel string) error {
		f, _, err := openRegular(d, rel)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err = io.ReadAll(f)
		return err
	})
	return b, err
}

func deleteInterface(name string) []string { return []string{"ip", "link", "delete", "dev", name} }

// removeVLANs runs r. It deletes the interfaces even if the reload fails: the
// next apply may not know their names anymore.
func (a *Agent) removeVLANs(ctx context.Context, r vlanRemoval) error {
	var errs []error
	if err := a.System.Run(ctx, r.reload[0], r.reload[1:]...); err != nil {
		errs = append(errs, err)
	}
	for _, name := range r.interfaces {
		if err := a.removeInterface(ctx, name); err != nil {
			errs = append(errs, fmt.Errorf("removing VLAN interface %s, which the next apply won't retry: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// removeInterface deletes a network interface, unless it's already gone.
func (a *Agent) removeInterface(ctx context.Context, name string) error {
	sys := "/sys/class/net/" + name
	st, err := a.stat(sys)
	if err != nil || !st.Exists {
		return err
	}
	cmd := deleteInterface(name)
	if err := a.System.Run(ctx, cmd[0], cmd[1:]...); err != nil {
		// NetworkManager deletes the interfaces it made by itself, soon after
		// the reload, so it may have been first.
		if st, statErr := a.stat(sys); statErr == nil && !st.Exists {
			return nil
		}
		return err
	}
	return nil
}
