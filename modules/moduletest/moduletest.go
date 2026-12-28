// Package moduletest checks a module's Go type against its CUE definition,
// as hl checks its own modules, for a module's own tests, in hl or another
// Go module.
package moduletest

import (
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/modules"
)

// Definition loads the CUE definition def, such as "#Agent", of the CUE
// package in dir.
func Definition(t testing.TB, dir, def string) cue.Value {
	t.Helper()
	insts := load.Instances([]string{"."}, &load.Config{Dir: dir})
	if err := insts[0].Err; err != nil {
		t.Fatalf("loading %s: %v", dir, err)
	}
	v := cuecontext.New().BuildInstance(insts[0])
	if err := v.Err(); err != nil {
		t.Fatalf("loading %s: %v", dir, err)
	}
	d := v.LookupPath(cue.ParsePath(def))
	if !d.Exists() {
		t.Fatalf("%s has no definition %s", dir, def)
	}
	return d
}

// CheckSPIFFE checks that a module asks its host for the SPIRE agent
// (modules.Needs.SPIFFE) exactly when its CUE definition exports units,
// workloads or agents with SPIFFE IDs (schema.#Exports.spiffe): either alone
// gets them no SVID, or an agent nothing uses. options, an instance's options
// as JSON without a host module's module field, which def sets, are decoded
// into m, a pointer to the module's Go type, rejecting unknown fields, as hl
// decodes them, and unified with def.
func CheckSPIFFE(t testing.TB, def cue.Value, options string, m any) {
	t.Helper()
	if err := modules.Strict([]byte(options), m); err != nil {
		t.Fatalf("decoding %s: %v", options, err)
	}
	v := def.Unify(cuecontext.New().CompileString(options))
	if err := v.Validate(); err != nil {
		t.Fatalf("unifying %s: %v", options, err)
	}
	r, ok := m.(modules.Requester)
	needs := ok && r.Needs().SPIFFE
	exports := v.LookupPath(cue.ParsePath("#exports.spiffe")).Exists()
	if needs != exports {
		t.Errorf("with %s: asks for the SPIRE agent %v, but exports SPIFFE IDs %v", options, needs, exports)
	}
}
