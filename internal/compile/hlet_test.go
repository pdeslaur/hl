package compile

import (
	"encoding/json"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

// TestDashboardListsEveryContainer checks that the dashboard's spec.json
// lists each service's containers as its bundle renders them, the
// sidecars facets add included: what facets export (schema.#Exports
// containers) stays in step with what they render.
func TestDashboardListsEveryContainer(t *testing.T) {
	s := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
	dashboard, err := Service(s, "dashboard")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Services map[string]struct {
			Containers map[string]struct {
				Image string `json:"image"`
			} `json:"containers"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(fileText(t, dashboard, "/home/dashboard/.config/spec.json")), &spec); err != nil {
		t.Fatal(err)
	}
	if got, want := slices.Sorted(maps.Keys(spec.Services)), slices.Sorted(maps.Keys(s.Services)); !slices.Equal(got, want) {
		t.Fatalf("spec.json's services = %v, want %v", got, want)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Services)) {
		t.Run(name, func(t *testing.T) {
			b, err := Service(s, name)
			if err != nil {
				t.Fatal(err)
			}
			want := quadletImages(b)
			got := map[string]string{}
			for c, v := range spec.Services[name].Containers {
				got[c] = v.Image
			}
			if !maps.Equal(got, want) {
				t.Errorf("spec.json's containers = %v, want the bundle's %v", got, want)
			}
		})
	}
}

// quadletImages returns the image of each container quadlet in b, by
// container name.
func quadletImages(b *bundle.Bundle) map[string]string {
	images := map[string]string{}
	for _, f := range b.Files {
		name, ok := strings.CutSuffix(path.Base(f.Path), ".container")
		if !ok {
			continue
		}
		for _, p := range f.Parts {
			for line := range strings.Lines(p.Text) {
				if image, ok := strings.CutPrefix(strings.TrimSpace(line), "Image="); ok {
					images[name] = image
				}
			}
		}
	}
	return images
}

// fileText returns the text of the file at p in b.
func fileText(t *testing.T, b *bundle.Bundle, p string) string {
	t.Helper()
	for _, f := range b.Files {
		if f.Path == p {
			var text strings.Builder
			for _, part := range f.Parts {
				text.WriteString(part.Text)
			}
			return text.String()
		}
	}
	t.Fatalf("no file %s in %s's bundle", p, b.Scope)
	return ""
}
