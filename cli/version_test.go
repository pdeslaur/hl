package cli

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	for _, tc := range []struct {
		name string
		bi   debug.BuildInfo
		want string
	}{{
		name: "hl",
		bi:   debug.BuildInfo{Main: debug.Module{Path: hlModule, Version: "v0.3.1"}},
		want: "v0.3.1",
	}, {
		name: "custom",
		bi: debug.BuildInfo{
			Main: debug.Module{Path: "example.com/lab", Version: "(devel)"},
			Deps: []*debug.Module{{Path: "cuelang.org/go", Version: "v0.14.0"}, {Path: hlModule, Version: "v0.3.1"}},
		},
		want: "v0.3.1 (in example.com/lab)",
	}, {
		name: "replaced",
		bi: debug.BuildInfo{
			Main: debug.Module{Path: "example.com/lab"},
			Deps: []*debug.Module{{Path: hlModule, Version: "v0.3.1", Replace: &debug.Module{Path: "../hl", Version: "(devel)"}}},
		},
		want: "(devel) (in example.com/lab)",
	}, {
		name: "none",
		bi:   debug.BuildInfo{Main: debug.Module{Path: "example.com/other"}},
		want: "unknown",
	}} {
		if got := buildVersion(&tc.bi); got != tc.want {
			t.Errorf("%s: buildVersion = %q, want %q", tc.name, got, tc.want)
		}
	}
}
