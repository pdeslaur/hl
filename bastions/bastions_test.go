package bastions_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/bastions"
	// The bastion providers hl ships, which register themselves.
	_ "github.com/pdeslaur/hl/bastions/oci"
)

// definitions loads every CUE definition under bastions that names a
// provider, keyed by that provider id.
func definitions(t *testing.T) map[string]cue.Value {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	ctx := cuecontext.New()
	defs := map[string]cue.Value{}
	for _, e := range entries {
		dir := filepath.Join(".", e.Name())
		cueFiles, _ := filepath.Glob(filepath.Join(dir, "*.cue"))
		if !e.IsDir() || len(cueFiles) == 0 {
			continue
		}
		insts := load.Instances([]string{"."}, &load.Config{Dir: dir})
		if err := insts[0].Err; err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		v := ctx.BuildInstance(insts[0])
		if err := v.Err(); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		it, err := v.Fields(cue.Definitions(true))
		if err != nil {
			t.Fatal(err)
		}
		for it.Next() {
			id, err := it.Value().LookupPath(cue.ParsePath("provider")).String()
			if err != nil {
				continue // not a bastion definition
			}
			if _, dup := defs[id]; dup {
				t.Errorf("provider %q is defined twice in CUE", id)
			}
			defs[id] = it.Value()
		}
	}
	return defs
}

func TestEveryProviderHasADefinition(t *testing.T) {
	defs := definitions(t)
	for _, id := range bastions.IDs() {
		if _, ok := defs[id]; !ok {
			t.Errorf("provider %q has no CUE definition with provider: %q", id, id)
		}
	}
	for id := range defs {
		if _, ok := bastions.New(id); !ok {
			t.Errorf("CUE defines provider %q, which is not in the registry", id)
		}
	}
}

// TestOptionsMatch checks each provider's options, which are flat, by name:
// decoding catches a CUE option Go doesn't know, but not a Go field CUE
// lacks, which would stay empty.
func TestOptionsMatch(t *testing.T) {
	defs := definitions(t)
	for _, id := range bastions.IDs() {
		def, ok := defs[id]
		if !ok {
			continue
		}
		var inCUE []string
		it, err := def.Fields(cue.Optional(true))
		if err != nil {
			t.Fatal(err)
		}
		for it.Next() {
			if name := it.Selector().Unquoted(); name != "provider" {
				inCUE = append(inCUE, name)
			}
		}
		b, _ := bastions.New(id)
		var inGo []string
		for f := range reflect.TypeOf(b).Elem().Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			inGo = append(inGo, name)
		}
		slices.Sort(inCUE)
		slices.Sort(inGo)
		if !slices.Equal(inCUE, inGo) {
			t.Errorf("%s: CUE options %v, Go fields %v", id, inCUE, inGo)
		}
	}
}
