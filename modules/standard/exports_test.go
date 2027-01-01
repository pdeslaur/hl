package standard

import (
	"slices"
	"testing"

	"cuelang.org/go/cue"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/moduletest"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
)

// TestFacetFieldsMatch checks that hl.#FacetFields, the fields hl.#Lab
// looks into for what a service exports, are the facets hl registers: a
// facet missing from it would export nothing.
func TestFacetFieldsMatch(t *testing.T) {
	var fields []string
	if err := moduletest.Definition(t, "../..", "#FacetFields").Decode(&fields); err != nil {
		t.Fatal(err)
	}
	slices.Sort(fields)
	if want := modules.Facets(); !slices.Equal(fields, want) {
		t.Errorf("hl.#FacetFields = %v, want the registered facets %v", fields, want)
	}
}

// TestHostModulesExportWhatTheyNeed checks that a host module asking its
// host for the SPIRE agent exports the workloads it wants IDs for, and the
// reverse: every host module hl registers, without options, its zero value
// against its bare definition. moduletest.CheckSPIFFE checks a module with
// options, as restic's offsite copy needs.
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
		if exports := def.LookupPath(cue.ParsePath("#exports.spiffe")).Exists(); needs != exports {
			t.Errorf("%s: asks for SPIFFE %v, but exports SPIFFE workloads %v", id, needs, exports)
		}
	}
}

// TestServiceIDMatches checks that Go's Lab.ServiceID, which services'
// sidecars use, is the ID spire.#ServiceID registers.
func TestServiceIDMatches(t *testing.T) {
	v := moduletest.Definition(t, "../workloadidentity/spire", "#ServiceID")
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
