package hl_test

import (
	"slices"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/modules"
	_ "github.com/pdeslaur/hl/modules/standard"
)

// fields returns the regular fields of the definition #Service in the CUE
// package in dir, optional ones included.
func fields(t *testing.T, dir string) []string {
	t.Helper()
	insts := load.Instances([]string{"."}, &load.Config{Dir: dir})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().BuildInstance(insts[0])
	if err := v.Err(); err != nil {
		t.Fatal(err)
	}
	it, err := v.LookupPath(cue.ParsePath("#Service")).Fields(cue.Optional(true))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for it.Next() {
		names = append(names, it.Selector().Unquoted())
	}
	return names
}

// TestFacets checks that #Service has a field for each registered facet,
// and no other beside service.#Service's.
func TestFacets(t *testing.T) {
	core := fields(t, "modules/service")
	var got []string
	for _, f := range fields(t, ".") {
		if !slices.Contains(core, f) {
			got = append(got, f)
		}
	}
	slices.Sort(got)
	if want := modules.Facets(); !slices.Equal(got, want) {
		t.Errorf("#Service's facet fields = %v, want the registered facets %v", got, want)
	}
	for _, f := range modules.Facets() {
		if slices.Contains(core, f) {
			t.Errorf("facet %s has the name of a field of service.#Service", f)
		}
	}
}

// TestImplied checks the rules between facets in #Service: what acts as the
// service implies workloadidentity.
func TestImplied(t *testing.T) {
	insts := load.Instances([]string{"."}, &load.Config{Dir: "."})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	ctx := cuecontext.New()
	service := ctx.BuildInstance(insts[0]).LookupPath(cue.ParsePath("#Service"))
	const core = `name: "svc", uid: 2000, host: "h", module: "service", containers: app: image: "x.io/a"`
	for _, tc := range []struct {
		name     string
		spec     string
		identity bool
	}{
		{name: "nothing", spec: core},
		{name: "mtls", spec: core + "\n" + `mtls: {target: 8080, callers: a: id: "spiffe://td/svc/a"}`, identity: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := service.Unify(ctx.CompileString(tc.spec))
			if err := v.Validate(cue.Concrete(true)); err != nil {
				t.Fatal(err)
			}
			if got := v.LookupPath(cue.ParsePath("workloadidentity")).Exists(); got != tc.identity {
				t.Errorf("workloadidentity set: %v, want %v", got, tc.identity)
			}
		})
	}
}
