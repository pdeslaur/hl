package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
)

const (
	applyNetplan = "netplan apply"
	reloadNM     = "nmcli connection reload"
	delete10     = "ip link delete dev eth0.10"
	delete20     = "ip link delete dev eth0.20"
)

// vlanModules are modules/network's implementations.
var vlanModules = map[string]func(ids ...int) modules.Module{
	"netplan":        func(ids ...int) modules.Module { return &netplan.Netplan{VLANs: vlans(ids)} },
	"networkmanager": func(ids ...int) modules.Module { return &networkmanager.NetworkManager{VLANs: vlans(ids)} },
}

func vlans(ids []int) []modules.VLAN {
	var vs []modules.VLAN
	for _, id := range ids {
		vs = append(vs, modules.VLAN{ID: id, MTU: id / 20 * 1400}) // some with an MTU
	}
	return vs
}

// vlanBundle is the host layer with the files the module renders for ids, or
// none without ids.
func vlanBundle(t *testing.T, netconfig string, ids ...int) (*wire.Resolved, *blobs) {
	t.Helper()
	res, bl := &wire.Resolved{Host: "test", Scope: wire.ScopeHost}, &blobs{}
	if len(ids) == 0 {
		return res, bl
	}
	b := &bundle.Bundle{}
	mb := modules.NewBuilder(b, "vlans", map[string]string{})
	if err := vlanModules[netconfig](ids...).Render(modules.Host{Name: "test", Link: "eth0"}, mb); err != nil {
		t.Fatal(err)
	}
	if err := mb.Err(); err != nil {
		t.Fatal(err)
	}
	for _, f := range b.Files {
		data := f.Redacted()
		res.Files = append(res.Files, wire.ResolvedFile{
			Path: f.Path, Owner: owner, Mode: f.Mode, Trigger: f.Trigger, Interfaces: f.Interfaces, SHA256: sum(data),
		})
		bl.entries = append(bl.entries, [2]string{sum(data), data})
	}
	return res, bl
}

// newVLANFixture is a host with the VLANs ids applied and up, next to its link
// and a VLAN hl doesn't manage. Deleting an interface removes it.
func newVLANFixture(t *testing.T, netconfig string, ids ...int) (*fixture, *fakeSystem) {
	t.Helper()
	fx, sys := newSystemdFixture(t)
	res, b := vlanBundle(t, netconfig, ids...)
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"eth0", "eth0.10", "eth0.20", "eth0.99"} {
		fx.write(sysNet(name), "", 0o644)
	}
	sys.take()
	sys.running = func(cmd string) {
		if name, ok := strings.CutPrefix(cmd, "ip link delete dev "); ok && !sys.fail[cmd] {
			if err := os.Remove(filepath.Join(fx.root, sysNet(name))); err != nil {
				t.Error(err)
			}
		}
	}
	return fx, sys
}

func sysNet(name string) string { return "/sys/class/net/" + name }

func actions(r *wire.Report) []string {
	var out []string
	for _, a := range r.Actions {
		out = append(out, a.Verb+" "+a.Unit)
	}
	return out
}

// The agent can't import the modules, so it has its own copy of the paths and
// of netplan's trigger, and reads the names back from netplan's file.
func TestVLANsMatchModules(t *testing.T) {
	assertEqual(t, "netplan's path", netplanVLANs, netplan.Path)
	assertEqual(t, "NetworkManager's directory", nmConnections, networkmanager.Dir)
	for netconfig := range vlanModules {
		t.Run(netconfig, func(t *testing.T) {
			fx, _ := newVLANFixture(t, netconfig, 10, 20)
			res, _ := vlanBundle(t, netconfig, 10, 20)
			var found, rendered []string
			for _, f := range res.Files {
				r, err := fx.agent.staleVLANs(f.Path, nil)
				if err != nil {
					t.Fatal(err)
				}
				if r != nil {
					found = append(found, r.interfaces...)
				}
				rendered = append(rendered, f.Interfaces...)
				if f.Path == netplanVLANs {
					assertEqual(t, "netplan's trigger", netplanApply, f.Trigger)
				}
			}
			assertEqual(t, "interfaces read back", found, []string{"eth0.10", "eth0.20"})
			assertEqual(t, "interfaces rendered", rendered, found)
		})
	}
}

func TestRemovedVLANs(t *testing.T) {
	for _, tc := range []struct {
		name, netconfig string
		left            []int
		want            []string // commands, in order
	}{
		{"NetworkManager, one of several", "networkmanager", []int{20}, []string{reloadNM, delete10}},
		{"NetworkManager, all", "networkmanager", nil, []string{reloadNM, delete10, delete20}},
		{"netplan, one of several", "netplan", []int{20}, []string{applyNetplan, delete10}},
		{"netplan, all", "netplan", nil, []string{applyNetplan, delete10, delete20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, sys := newVLANFixture(t, tc.netconfig, 10, 20)

			// An earlier version's manifest records no trigger or interface.
			raw := fx.read("/state/manifest.json")
			if strings.Contains(raw, "trigger") || strings.Contains(raw, "interfaces") {
				t.Fatalf("the manifest differs from earlier versions': %s", raw)
			}

			res, b := vlanBundle(t, tc.netconfig, tc.left...)
			dry, err := fx.reconcile(res, &blobs{}, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, cmd := range tc.want {
				if n := strings.Count(strings.Join(actions(dry), "\n")+"\n", "run "+cmd+"\n"); n != 1 {
					t.Errorf("planned actions = %q, want %q once", actions(dry), cmd)
				}
			}
			assertEqual(t, "commands of the dry run", len(sys.take()), 0)
			fx.assertPresent(sysNet("eth0.10"))

			if _, err := fx.reconcile(res, b, false); err != nil {
				t.Fatal(err)
			}
			got := slices.DeleteFunc(sys.take(), func(c string) bool { return strings.HasPrefix(c, "sysctl ") })
			assertEqual(t, "commands", got, tc.want)
			fx.assertMissing(sysNet("eth0.10"))
			if len(tc.left) == 0 {
				fx.assertMissing(sysNet("eth0.20"))
			} else {
				fx.assertPresent(sysNet("eth0.20"))
			}
			fx.assertPresent(sysNet("eth0"))
			fx.assertPresent(sysNet("eth0.99"))

			// Once removed, there's nothing left to do.
			if _, err := fx.reconcile(res, &blobs{}, false); err != nil {
				t.Fatal(err)
			}
			assertEqual(t, "commands of a second apply", len(sys.take()), 0)
		})
	}
}

// Adding or changing a VLAN removes none, and still runs the trigger.
func TestKeptVLANs(t *testing.T) {
	for netconfig, trigger := range map[string]string{
		"netplan":        applyNetplan,
		"networkmanager": `sh -c nmcli connection load "$1" && nmcli connection up id "$2" _ ` + nmConnections + "/eth0.20.nmconnection eth0.20",
	} {
		t.Run(netconfig, func(t *testing.T) {
			fx, sys := newVLANFixture(t, netconfig, 10)
			res, b := vlanBundle(t, netconfig, 10, 20)
			if _, err := fx.reconcile(res, b, false); err != nil {
				t.Fatal(err)
			}
			cmds := sys.take()
			assertOrder(t, cmds, trigger)
			if slices.Contains(cmds, delete10) || slices.Contains(cmds, reloadNM) {
				t.Errorf("commands = %q, want no removal", cmds)
			}
		})
	}
}

// A VLAN that another manager's file now defines stays.
func TestVLANsChangeManager(t *testing.T) {
	fx, sys := newVLANFixture(t, "netplan", 10, 20)
	res, b := vlanBundle(t, "networkmanager", 20)
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), applyNetplan, delete10)
	fx.assertMissing(sysNet("eth0.10"))
	fx.assertPresent(sysNet("eth0.20"))
}

func TestVLANRemovalFailureIsReported(t *testing.T) {
	for netconfig, reload := range map[string]string{"netplan": applyNetplan, "networkmanager": reloadNM} {
		t.Run(netconfig, func(t *testing.T) {
			fx, sys := newVLANFixture(t, netconfig, 10, 20)
			sys.fail[delete10] = true
			res, b := vlanBundle(t, netconfig)
			if _, err := fx.reconcile(res, b, false); err == nil || !strings.Contains(err.Error(), "eth0.10") || strings.Contains(err.Error(), "eth0.20") {
				t.Errorf("err = %v, want eth0.10's failure alone", err)
			}
			fx.assertMissing(sysNet("eth0.20"))
		})
		t.Run(netconfig+" reload", func(t *testing.T) {
			fx, sys := newVLANFixture(t, netconfig, 10)
			sys.fail[reload] = true
			res, b := vlanBundle(t, netconfig)
			if _, err := fx.reconcile(res, b, false); err == nil {
				t.Error("a failed reload wasn't reported")
			}
			fx.assertMissing(sysNet("eth0.10"))
		})
	}
}

// NetworkManager may delete the interface before the agent looks, or between
// that and the agent's own attempt, which then fails.
func TestVLANAlreadyGone(t *testing.T) {
	for name, goneAt := range map[string]string{"before": reloadNM, "meanwhile": delete10} {
		t.Run(name, func(t *testing.T) {
			fx, sys := newVLANFixture(t, "networkmanager", 10)
			sys.fail[delete10] = true
			sys.running = func(cmd string) {
				if cmd == goneAt {
					if err := os.Remove(filepath.Join(fx.root, sysNet("eth0.10"))); err != nil {
						t.Error(err)
					}
				}
			}
			res, b := vlanBundle(t, "networkmanager")
			if _, err := fx.reconcile(res, b, false); err != nil {
				t.Errorf("err = %v, want an interface already gone to succeed", err)
			}
			assertEqual(t, "tried to delete it", slices.Contains(sys.take(), delete10), name == "meanwhile")
		})
	}
}

// A netplan file hl didn't write isn't hl's to clean up after, nor are names
// hl doesn't give.
func TestForeignVLANsStay(t *testing.T) {
	const vlan = "    eth0.99:\n      id: 99\n      link: eth0\n"
	fx, sys := newVLANFixture(t, "networkmanager")
	fx.write(netplanVLANs, "network:\n  vlans:\n"+vlan, 0o600)
	res, b := vlanBundle(t, "netplan", 10)
	if _, err := fx.reconcile(res, b, false); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, sys.take(), applyNetplan)
	fx.assertPresent(sysNet("eth0.99"))

	fx.write(netplanVLANs, "network:\n  vlans:\n    eth0:\n      id: 99\n      link: eth1\n    -x.5:\n      id: 5\n      link: -x\n", 0o600)
	r, err := fx.agent.staleVLANs(netplanVLANs, nil)
	if err != nil || r != nil {
		t.Errorf("removal = %+v, %v, want none", r, err)
	}
}

// The removal doesn't wait for the triggers, which a failed quadlet check
// skips and the next apply wouldn't retry.
func TestVLANsGoDespiteFailedQuadlets(t *testing.T) {
	fx, sys := newVLANFixture(t, "netplan", 10, 20)
	fx.write(userGenerator, "", 0o755)
	sys.fail[fmt.Sprintf("runuser -u svc -- env -C /home/svc XDG_RUNTIME_DIR=/run/user/%d %s -dryrun", os.Getuid(), userGenerator)] = true
	host, b := vlanBundle(t, "netplan", 20)
	svc, sb := svcSpec()
	b.entries = append(b.entries, sb.entries...)
	if _, err := fx.agent.Reconcile(t.Context(), []*wire.Resolved{host, svc}, b, false); err == nil || !strings.Contains(err.Error(), "ShmSize") {
		t.Fatalf("err = %v, want the quadlet check's", err)
	}
	assertOrder(t, sys.take(), applyNetplan, delete10)
	fx.assertMissing(sysNet("eth0.10"))
}
