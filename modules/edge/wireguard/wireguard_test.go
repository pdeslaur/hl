package wireguard

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/edge"
	"github.com/pdeslaur/hl/pod"
)

func tunnel() *edge.Edge {
	w := &WireGuard{}
	w.Address.IPv4, w.Address.IPv6 = "10.99.8.1", "fd99::801"
	w.Peer.PublicKey, w.Peer.Endpoint = "mQ0Y3S8B1x2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7rs=", "203.0.113.7:51820"
	return &edge.Edge{Ports: []int{8443, 9443}, Impl: w}
}

// TestExtend checks the tunnel: its peer, its firewall and the root unit
// setting them up in the service's namespace.
func TestExtend(t *testing.T) {
	s := modules.Service{Name: "svc", Namespace: &modules.Namespace{Path: "/run/user/2099/netns/svc", Network: "svc-network.service"}}
	b := &bundle.Bundle{}
	mb := modules.NewBuilder(b, "svc", map[string]string{})
	if err := tunnel().Extend(s, &pod.Pod{Name: "svc"}, mb); err != nil {
		t.Fatal(err)
	}
	if err := mb.Err(); err != nil {
		t.Fatal(err)
	}
	files := map[string]bundle.File{}
	for _, f := range b.Files {
		files[f.Path] = f
	}
	for path, want := range map[string]string{
		"/etc/wireguard/svc.conf":                   "Endpoint = 203.0.113.7:51820\n",
		"/etc/wireguard/svc.nft":                    "tcp dport { 8443, 9443 } accept\n",
		"/etc/systemd/system/svc-wireguard.service": "BindsTo=svc-network.service\n",
	} {
		f, ok := files[path]
		if !ok {
			t.Errorf("no %s", path)
			continue
		}
		if f.Unit != "svc-wireguard.service" || !strings.Contains(f.Parts[0].Text, want) {
			t.Errorf("%s: unit %q, lacks %q:\n%s", path, f.Unit, want, f.Parts[0].Text)
		}
	}
	if u := files["/etc/systemd/system/svc-wireguard.service"]; !strings.Contains(u.Parts[0].Text, "nsenter --net=/run/user/2099/netns/svc -- ip link add wg0 type wireguard") {
		t.Errorf("unit doesn't create wg0 in the namespace:\n%s", u.Parts[0].Text)
	}
	if len(b.Units) != 1 || b.Units[0].Name != "svc-wireguard.service" || !b.Units[0].Enable {
		t.Errorf("units = %+v", b.Units)
	}
	if strings.Join(b.Packages, " ") != "wireguard-tools nftables" {
		t.Errorf("packages = %v", b.Packages)
	}
}

// TestExtendNeedsMacvlan checks that a service off a macvlan network is
// refused.
func TestExtendNeedsMacvlan(t *testing.T) {
	mb := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	if err := tunnel().Extend(modules.Service{Name: "svc"}, &pod.Pod{Name: "svc"}, mb); err == nil || !strings.Contains(err.Error(), "needs a macvlan network") {
		t.Errorf("err = %v, want a macvlan network asked for", err)
	}
}

// TestExtendRefusesDomains checks that an edge's domains, which WireGuard
// doesn't carry, are refused, and its ports needed.
func TestExtendRefusesDomains(t *testing.T) {
	s := modules.Service{Name: "svc", Namespace: &modules.Namespace{Path: "/run/user/2099/netns/svc"}}
	for _, tc := range []struct {
		name string
		edit func(*edge.Edge)
		want string
	}{
		{"domains", func(e *edge.Edge) { e.Domains = []string{"svc.example"} }, "not edge.domains"},
		{"no ports", func(e *edge.Edge) { e.Ports = nil }, "needs edge.ports"},
	} {
		e := tunnel()
		tc.edit(e)
		mb := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
		if err := e.Extend(s, &pod.Pod{Name: "svc"}, mb); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}
