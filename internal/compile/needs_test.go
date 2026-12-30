package compile

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
)

// testRequester is a module asking its host for the host module Asks names.
type testRequester struct {
	Asks string `json:"asks"`
}

func (*testRequester) Render(modules.Host, *modules.Builder) error { return nil }

func (r *testRequester) Needs() modules.Needs { return asking(r.Asks) }

func asking(name string) modules.Needs {
	return modules.Needs{Modules: []modules.HostModule{{Name: name, Module: &testWorkload{Name: name}}}}
}

// testNeeds is a module asking its host for the capabilities its options name.
type testNeeds struct {
	Podman bool `json:"podman"`
	SPIFFE bool `json:"spiffe"`
}

func (*testNeeds) Render(modules.Host, *modules.Builder) error { return nil }

func (n *testNeeds) Needs() modules.Needs {
	return modules.Needs{Podman: n.Podman, SPIFFE: n.SPIFFE}
}

// record, if set, gets what the compiler passes to the capability providers.
var record func(modules.HostSpec, []modules.CapabilityRequest)

func init() {
	modules.Register("compiletest.requester", func() any { return new(testRequester) })
	modules.Register("compiletest.needs", func() any { return new(testNeeds) })
	modules.RegisterProvider("compiletest.recorder", 0, modules.ProviderFunc(
		func(h modules.HostSpec, reqs []modules.CapabilityRequest) ([]modules.HostModule, error) {
			if record != nil {
				record(h, reqs)
			}
			return nil, nil
		}))
}

func TestProviders(t *testing.T) {
	platform := bundle.Platform{Arch: "amd64", Init: bundle.Systemd, NetConfig: "netplan"}
	s := &spec.Spec{
		NAS:      json.RawMessage(`{"server":"nas"}`),
		Identity: json.RawMessage(`{"trustDomain":"example.com"}`),
		Networks: map[string]spec.Network{"iot": {Macvlan: &spec.Macvlan{VLAN: 10, MTU: 9000}}},
		Hosts: map[string]spec.Host{"h": {
			Platform:  platform,
			Link:      "eth0",
			Shims:     []string{"lan"},
			VLANs:     []string{"iot"},
			NAS:       json.RawMessage(`{"options":"soft"}`),
			Identity:  json.RawMessage(`{"x509pop":{"certificate":"CERT"}}`),
			Services:  []string{"web"},
			Workloads: []string{"quiet", "worker"},
		}},
		Services: map[string]json.RawMessage{
			"web": json.RawMessage(`{"module":"compiletest.requester","asks":"for-service"}`),
		},
		Workloads: map[string]json.RawMessage{
			"quiet":  json.RawMessage(`{"module":"compiletest.workload","name":"quiet"}`),
			"worker": json.RawMessage(`{"module":"compiletest.requester","asks":"for-workload"}`),
		},
	}
	hostModules := []instance{
		{"quiet", &testWorkload{Name: "quiet"}},
		{"unit", &testRequester{Asks: "for-module"}},
	}

	var gotHost modules.HostSpec
	var gotReqs []modules.CapabilityRequest
	record = func(h modules.HostSpec, reqs []modules.CapabilityRequest) { gotHost, gotReqs = h, reqs }
	t.Cleanup(func() { record = nil })

	got, err := providers(s, "h", hostModules)
	if err != nil {
		t.Fatal(err)
	}

	wantReqs := []modules.CapabilityRequest{
		{From: "web", Needs: asking("for-service")},
		{From: "worker", Needs: asking("for-workload")},
		{From: "hosts.h.modules.unit", Needs: asking("for-module")},
		{From: "hosts.h.vlans", Needs: modules.Needs{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}}}},
	}
	if !reflect.DeepEqual(gotReqs, wantReqs) {
		t.Errorf("requests:\n got %+v\nwant %+v", gotReqs, wantReqs)
	}

	wantHost := modules.HostSpec{
		Name: "h", Platform: platform, Link: "eth0",
		Shims: []string{"lan"},
		Lab: map[string]json.RawMessage{
			"nas":      json.RawMessage(`{"server":"nas"}`),
			"identity": json.RawMessage(`{"trustDomain":"example.com"}`),
		},
		HostConfig: map[string]json.RawMessage{
			"nas":      json.RawMessage(`{"options":"soft"}`),
			"identity": json.RawMessage(`{"x509pop":{"certificate":"CERT"}}`),
		},
	}
	if !reflect.DeepEqual(gotHost, wantHost) {
		t.Errorf("host:\n got %+v\nwant %+v", gotHost, wantHost)
	}

	var names []string
	for _, in := range got {
		names = append(names, in.name)
	}
	// The shim brings netns.
	if want := []string{"netns", "vlans", "for-module", "for-service", "for-workload"}; !reflect.DeepEqual(names, want) {
		t.Errorf("instances = %v, want %v", names, want)
	}
}

func TestProvidersRejectVLANs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		network spec.Network
	}{
		{"an untagged macvlan", spec.Network{Macvlan: &spec.Macvlan{}}},
		{"the host's network", spec.Network{Host: &struct{}{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &spec.Spec{
				Networks: map[string]spec.Network{"net": tc.network},
				Hosts: map[string]spec.Host{"h": {
					Platform: bundle.Platform{NetConfig: "netplan"},
					VLANs:    []string{"net"},
				}},
			}
			_, err := providers(s, "h", nil)
			if want := "vlans: net is not a tagged macvlan network"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}

// hostWithWorkload is a lab whose host h runs the workload w.
func hostWithWorkload(w string) *spec.Spec {
	return &spec.Spec{
		Hosts: map[string]spec.Host{"h": {
			Platform:  bundle.Platform{Arch: "amd64", Init: bundle.Systemd, Packages: bundle.Apt},
			Workloads: []string{"w"},
		}},
		Workloads: map[string]json.RawMessage{"w": json.RawMessage(w)},
	}
}

func TestHostProvidesWorkloadNeeds(t *testing.T) {
	b, err := Host(hostWithWorkload(`{"module":"compiletest.needs","podman":true}`), "h")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.Packages, "podman") {
		t.Errorf("packages = %v, want podman, which the workload needs", b.Packages)
	}
}

func TestHostRejectsNeeds(t *testing.T) {
	hostWithVLAN := func(network string) *spec.Spec {
		return &spec.Spec{
			Networks: map[string]spec.Network{"net": {Macvlan: &spec.Macvlan{}}},
			Hosts: map[string]spec.Host{"h": {
				Platform: bundle.Platform{Arch: "amd64", Init: bundle.Systemd, NetConfig: "netplan"},
				Link:     "eth0",
				VLANs:    []string{network},
			}},
		}
	}
	for _, tc := range []struct {
		name string
		spec *spec.Spec
		want string
	}{
		{"an undecodable workload", hostWithWorkload(`{"module":"nope"}`), `host h: workload w: unknown module "nope"`},
		{"a SPIFFE ID without an identity", hostWithWorkload(`{"module":"compiletest.needs","spiffe":true}`), "host h: w uses a SPIFFE ID, but the lab sets no identity"},
		{"an untagged VLAN", hostWithVLAN("net"), "host h: vlans: net is not a tagged macvlan network"},
		{"a VLAN of no network", hostWithVLAN("missing"), "host h: vlans: missing is not a tagged macvlan network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Host(tc.spec, "h"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
