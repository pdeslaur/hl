package modules

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/pod"
)

// hostModule is a host module registered under a concept's prefix.
type hostModule struct {
	Name string `json:"name"`
}

func (*hostModule) Render(Host, *Builder) error { return nil }

// impl is an implementation of the concept registrytest.
type impl struct{}

func (*impl) Extend(Service, *pod.Pod, *Builder) error { return nil }

func init() {
	Register("registrytest.impl", func() any { return new(impl) })
	Register("registrytest.impl.host", func() any { return new(hostModule) })
}

func TestImplementationsSkipHostModules(t *testing.T) {
	if got := Implementations("registrytest"); !slices.Equal(got, []string{"impl"}) {
		t.Errorf("implementations = %v, want [impl]", got)
	}
	if !slices.Contains(Modules(), "registrytest.impl.host") || slices.Contains(Modules(), "registrytest.impl") {
		t.Errorf("modules = %v, want the host module alone", Modules())
	}
}

func TestDecode(t *testing.T) {
	m, err := Decode(json.RawMessage(`{"module": "registrytest.impl.host", "name": "x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := m.(*hostModule); !ok || h.Name != "x" {
		t.Errorf("decoded %#v", m)
	}
	for _, tc := range []struct{ raw, want string }{
		{`{"module": "registrytest.impl"}`, `unknown module "registrytest.impl"`},
		{`{"module": "registrytest.impl.host", "nme": "x"}`, `nme`},
	} {
		if _, err := Decode(json.RawMessage(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Decode(%s) = %v, want %q", tc.raw, err, tc.want)
		}
	}
}

func TestWorkloadRegistry(t *testing.T) {
	k := WorkloadKind{Command: "registrytest-wk", Module: "registrytest.impl.host", Short: "test"}
	RegisterWorkload(k)
	t.Cleanup(func() { delete(workloadKinds, k.Command) })

	if !slices.ContainsFunc(WorkloadKinds(), func(got WorkloadKind) bool { return got.Command == k.Command && got.Module == k.Module }) {
		t.Errorf("WorkloadKinds() = %v, want %v", WorkloadKinds(), k)
	}
	if id, err := ModuleID(json.RawMessage(`{"module":"registrytest.impl.host"}`)); err != nil || id != "registrytest.impl.host" {
		t.Errorf("ModuleID = %q, %v", id, err)
	}
	if _, err := ModuleID(json.RawMessage(`{}`)); err == nil {
		t.Errorf("ModuleID({}) = nil, want error")
	}
	for _, bad := range []WorkloadKind{
		{Command: "", Module: "x"},
		{Command: "foo", Module: ""},
		{Command: "host", Module: "x"},
		k,
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("RegisterWorkload(%+v) did not panic", bad)
				}
			}()
			RegisterWorkload(bad)
		}()
	}
}
