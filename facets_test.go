package hl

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
// service implies workloadidentity, and matrix calls tuwunel-svid-sts over
// mTLS, whether or not the service sets mtls itself.
func TestImplied(t *testing.T) {
	insts := load.Instances([]string{"."}, &load.Config{Dir: "."})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	ctx := cuecontext.New()
	service := ctx.BuildInstance(insts[0]).LookupPath(cue.ParsePath("#Service"))
	const core = `name: "svc", uid: 2000, host: "h", module: "service", containers: app: image: "x.io/a"`
	const matrix = `matrix: {homeserver: "https://m.example", sts: {service: "sts", audience: "a"}, allowedUsers: ["@a:m.example"]}`
	// What a lab derives for every call, as testdata/lab does, which adds no
	// call itself.
	const derived = `mtls?: calls?: [string]: {localPort: *9000 | int, address: "callee.example:9443", spiffeID: "spiffe://td/svc/callee"}`
	for _, tc := range []struct {
		name     string
		spec     string
		identity bool
		calls    []string
	}{
		{name: "nothing", spec: core},
		{name: "mtls", spec: core + "\n" + `mtls: {target: 8080, callers: a: id: "spiffe://td/svc/a"}`, identity: true},
		{name: "smtp", spec: core + "\nsmtp: {}", identity: true},
		{name: "oidc", spec: core + "\n" + `oidc: issuer: "https://id.example"`, identity: true},
		{name: "matrix", spec: core + "\n" + matrix + "\n" + derived, identity: true, calls: []string{"sts"}},
		{name: "matrix beside other calls", spec: core + "\n" + matrix + "\n" + derived + "\n" + `mtls: calls: b: localPort: 9001`, identity: true, calls: []string{"b", "sts"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := service.Unify(ctx.CompileString(tc.spec))
			if err := v.Validate(cue.Concrete(true)); err != nil {
				t.Fatal(err)
			}
			if got := v.LookupPath(cue.ParsePath("workloadidentity")).Exists(); got != tc.identity {
				t.Errorf("workloadidentity set: %v, want %v", got, tc.identity)
			}
			var calls []string
			if it, err := v.LookupPath(cue.ParsePath("mtls.calls")).Fields(); err == nil {
				for it.Next() {
					calls = append(calls, it.Selector().Unquoted())
				}
				slices.Sort(calls)
			}
			if !slices.Equal(calls, tc.calls) {
				t.Errorf("mtls.calls = %v, want %v", calls, tc.calls)
			}
			if tc.calls != nil {
				url, _ := v.LookupPath(cue.ParsePath("containers.relay.env.STS_URL")).String()
				if url != "http://sts:9000/" {
					t.Errorf("STS_URL = %q", url)
				}
			}
		})
	}
}
