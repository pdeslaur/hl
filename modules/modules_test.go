package modules

import (
	"slices"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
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
