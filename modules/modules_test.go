package modules

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/pod"
)

// TestHold checks that units added while holding come after the units added
// before Release.
func TestHold(t *testing.T) {
	b := &bundle.Bundle{}
	mb := NewBuilder(b, "svc", map[string]string{})
	mb.Unit(bundle.Unit{Name: "a"})
	if err := mb.Hold(func() error {
		mb.Unit(bundle.Unit{Name: "held"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	mb.Unit(bundle.Unit{Name: "b"})
	mb.Release()
	var names []string
	for _, u := range b.Units {
		names = append(names, u.Name)
	}
	if want := []string{"a", "b", "held"}; !slices.Equal(names, want) {
		t.Errorf("units = %v, want %v", names, want)
	}
}

// concept is a facet carried out by an implementation.
type concept struct{ impl any }

func (concept) Extend(Service, *pod.Pod, *Builder) error { return nil }
func (c concept) Implementation() any                    { return c.impl }

type header struct{}

func (header) ClientIPHeader() string { return "X" }

// TestFindLooksIntoImplementations checks that Find finds what a concept's
// implementation does.
func TestFindLooksIntoImplementations(t *testing.T) {
	type fronted interface{ ClientIPHeader() string }
	if _, ok := Find[fronted]([]Facet{concept{}}); ok {
		t.Error("found an implementation in a concept without one")
	}
	if f, ok := Find[fronted]([]Facet{concept{header{}}}); !ok || f.ClientIPHeader() != "X" {
		t.Errorf("Find = %v, %v", f, ok)
	}
}

// TestDecodeConceptNamesOne checks that a concept names one implementation.
func TestDecodeConceptNamesOne(t *testing.T) {
	Register("testconcept.a", func() any { return new(struct{}) })
	Register("testconcept.b", func() any { return new(struct{}) })
	var opts struct{}
	if _, err := DecodeConcept("testconcept", []byte(`{"a": {}, "b": {}}`), &opts); err == nil || !strings.Contains(err.Error(), "more than one implementation: [a b]") {
		t.Errorf("err = %v", err)
	}
	if impl, err := DecodeConcept("testconcept", []byte(`{"a": {}}`), &opts); err != nil || impl == nil {
		t.Errorf("impl, err = %v, %v", impl, err)
	}
}
