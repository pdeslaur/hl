package ghostunnel

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/pod"
)

// TestExtend checks the sidecars: a server for the callers allowed
// everything, one for each listener of limited callers, forwarding to its
// listener on the proxy, and a client for each call.
func TestExtend(t *testing.T) {
	up := []mtls.Request{{Method: "POST", Path: "/up"}}
	m := &mtls.MTLS{
		Port: 9443, Target: 8080,
		Callers: map[string]mtls.Caller{
			"a": {ID: "spiffe://td/svc/a"},
			"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}},
			"r": {ID: "spiffe://td/host/r/up", Port: 9445, Requests: up},
			"s": {ID: "spiffe://td/host/s/up", Port: 9445, Requests: up},
		},
		Calls: map[string]mtls.Call{"b": {LocalPort: 19000, Address: "b.example:9443", SPIFFEID: "spiffe://td/svc/b"}},
	}
	p := &pod.Pod{Name: "svc"}
	b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	if err := (&Ghostunnel{Image: "x.io/ghostunnel"}).Extend(modules.Service{Name: "svc", Facets: identity}, m, p, b); err != nil {
		t.Fatal(err)
	}
	sidecars := map[string]string{
		"svc-mtls":      "server --listen 0.0.0.0:9443 --target 127.0.0.1:8080 --allow-uri spiffe://td/svc/a" + workloadAPI,
		"svc-mtls-g":    "server --listen 0.0.0.0:9444 --target 127.0.0.1:2020 --allow-uri spiffe://td/svc/g" + workloadAPI,
		"svc-mtls-9445": "server --listen 0.0.0.0:9445 --target 127.0.0.1:2021 --allow-uri spiffe://td/host/r/up --allow-uri spiffe://td/host/s/up" + workloadAPI,
		"svc-mtls-b":    "client --listen 127.0.0.1:19000 --target b.example:9443 --verify-uri spiffe://td/svc/b" + workloadAPI,
	}
	if got := len(p.Containers()); got != len(sidecars) {
		t.Errorf("%d containers, want %d", got, len(sidecars))
	}
	for name, want := range sidecars {
		c := p.Container(name)
		if c == nil {
			t.Errorf("no container %s", name)
			continue
		}
		if c.Exec != want || c.Image != "x.io/ghostunnel" {
			t.Errorf("%s: image %s, exec %q, want %q", name, c.Image, c.Exec, want)
		}
		if want := []string{workloadAPIVolume}; !slices.Equal(c.Volume, want) {
			t.Errorf("%s: volumes %v, want %v", name, c.Volume, want)
		}
	}
}

// TestExtendRefuses checks that a service needs a workload identity, and that
// its containers can't take a sidecar's name.
func TestExtendRefuses(t *testing.T) {
	call := &mtls.MTLS{Calls: map[string]mtls.Call{"b": {LocalPort: 19000, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}}}
	socket := &mtls.MTLS{Callers: map[string]mtls.Caller{
		"k": {ID: "spiffe://td/svc/k", Port: 9446, Socket: &mtls.Socket{Volume: "run", Path: "internal.sock"}},
	}}
	for _, tt := range []struct {
		name      string
		m         *mtls.MTLS
		facets    []modules.Facet
		container string // already in the pod, if set
		want      string
	}{
		{"no workloadidentity", call, nil, "", "mtls.ghostunnel needs workloadidentity"},
		{"client sidecar's name", call, identity, "svc-mtls-b", "container mtls-b has the name of a ghostunnel sidecar"},
		{"socket sidecar's name", socket, identity, "svc-mtls-k", "container mtls-k has the name of a ghostunnel sidecar"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &pod.Pod{Name: "svc"}
			if tt.container != "" {
				p.Add(&pod.Container{Name: tt.container, Image: "x.io/a"})
			}
			b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
			err := (&Ghostunnel{}).Extend(modules.Service{Name: "svc", Volumes: []string{"run"}, Facets: tt.facets}, tt.m, p, b)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestExtendSocket checks a caller setting socket: a server of its own,
// forwarding to the socket in its volume, which it mounts.
func TestExtendSocket(t *testing.T) {
	m := &mtls.MTLS{Callers: map[string]mtls.Caller{
		"k": {ID: "spiffe://td/svc/k", Port: 9446, Socket: &mtls.Socket{Volume: "run", Path: "internal.sock"}},
	}}
	p := &pod.Pod{Name: "svc"}
	b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	if err := (&Ghostunnel{Image: "x.io/ghostunnel"}).Extend(modules.Service{Name: "svc", Volumes: []string{"run"}, Facets: identity}, m, p, b); err != nil {
		t.Fatal(err)
	}
	c := p.Container("svc-mtls-k")
	if c == nil {
		t.Fatal("no container svc-mtls-k")
	}
	if want := "server --listen 0.0.0.0:9446 --target unix:/run/mtls/internal.sock --allow-uri spiffe://td/svc/k" + workloadAPI; c.Exec != want {
		t.Errorf("exec %q, want %q", c.Exec, want)
	}
	if want := []string{workloadAPIVolume, "svc-run.volume:/run/mtls"}; !slices.Equal(c.Volume, want) {
		t.Errorf("volumes %v, want %v", c.Volume, want)
	}
	if got := len(p.Containers()); got != 1 {
		t.Errorf("%d containers, want only svc-mtls-k", got)
	}
}

// Every sidecar's command line ends with workloadAPI, and it mounts
// workloadAPIVolume, to reach SPIRE's Workload API.
const (
	workloadAPI       = " --use-workload-api-addr unix:///run/spire/agent/public/api.sock"
	workloadAPIVolume = "/run/spire/agent/public:/run/spire/agent/public:ro"
)

// identity gives the service its SPIFFE ID through spire, which mTLS
// implies.
var identity = []modules.Facet{&workloadidentity.WorkloadIdentity{Impl: &spire.Identity{}}}
