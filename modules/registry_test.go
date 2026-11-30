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
