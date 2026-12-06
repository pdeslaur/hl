package standard

import (
	"encoding/json"
	"slices"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// root loads hl's own CUE package, hl.#Lab and hl.#Service.
func root(t *testing.T) cue.Value {
	t.Helper()
	insts := load.Instances([]string{"."}, &load.Config{Dir: "../.."})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().BuildInstance(insts[0])
	if err := v.Err(); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestFacetFieldsMatch checks that hl.#FacetFields, the fields hl.#Lab
// looks into for what a service exports, are the facets hl registers: a
// facet missing from it would export nothing.
func TestFacetFieldsMatch(t *testing.T) {
	var fields []string
	if err := root(t).LookupPath(cue.ParsePath("#FacetFields")).Decode(&fields); err != nil {
		t.Fatal(err)
	}
	slices.Sort(fields)
	if want := modules.Facets(); !slices.Equal(fields, want) {
		t.Errorf("hl.#FacetFields = %v, want the registered facets %v", fields, want)
	}
}

// exportsSPIFFE reports whether a module's CUE value exports units or
// workloads with SPIFFE IDs.
func exportsSPIFFE(v cue.Value) bool {
	return v.LookupPath(cue.ParsePath("#exports.spiffe")).Exists()
}

// TestHostModulesExportWhatTheyNeed checks that a host module asking its
// host for the SPIRE agent exports the workloads it wants IDs for, and the
// reverse: either alone gets a unit no SVID, or an agent nothing uses.
func TestHostModulesExportWhatTheyNeed(t *testing.T) {
	defs := definitions(t)
	for _, id := range modules.Modules() {
		def, ok := defs[id]
		if !ok {
			continue
		}
		m, _ := modules.NewModule(id)
		r, ok := m.(modules.Requester)
		needs := ok && r.Needs().SPIFFE
		if exports := exportsSPIFFE(def); needs != exports {
			t.Errorf("%s: asks for SPIFFE %v, but exports SPIFFE workloads %v", id, needs, exports)
		}
	}
}

// TestResticExportsWhatItNeeds checks restic's offsite copy, which both
// asks for the SPIRE agent and exports its unit, and only then.
func TestResticExportsWhatItNeeds(t *testing.T) {
	insts := load.Instances([]string{"."}, &load.Config{Dir: "../backup/restic"})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	ctx := cuecontext.New()
	def := ctx.BuildInstance(insts[0]).LookupPath(cue.ParsePath("#Restic"))
	for name, options := range map[string]string{
		"offsite":    `{"repository": "/srv", "password": {"env": "P"}, "offsite": {"bucket": "lab-backups", "audience": "//iam.googleapis.com/x"}}`,
		"no offsite": `{"repository": "/srv", "password": {"env": "P"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var b restic.Backup
			if err := json.Unmarshal([]byte(options), &b); err != nil {
				t.Fatal(err)
			}
			v := def.Unify(ctx.CompileString(options))
			if err := v.Validate(); err != nil {
				t.Fatal(err)
			}
			if needs, exports := b.Needs().SPIFFE, exportsSPIFFE(v); needs != exports {
				t.Errorf("asks for SPIFFE %v, but exports SPIFFE units %v", needs, exports)
			}
		})
	}
}

// TestServiceIDMatches checks that Go's Lab.ServiceID, which services'
// sidecars use, is the ID spire.#ServiceID registers.
func TestServiceIDMatches(t *testing.T) {
	insts := load.Instances([]string{"."}, &load.Config{Dir: "../workloadidentity/spire"})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().BuildInstance(insts[0]).LookupPath(cue.ParsePath("#ServiceID"))
	v = v.FillPath(cue.ParsePath("trustDomain"), "example.com").FillPath(cue.ParsePath("service"), "media")
	got, err := v.LookupPath(cue.ParsePath("id")).String()
	if err != nil {
		t.Fatal(err)
	}
	lab := spire.Lab{TrustDomain: "example.com"}
	if want := lab.ServiceID("media"); got != want {
		t.Errorf("spire.#ServiceID = %q, Lab.ServiceID = %q", got, want)
	}
}
