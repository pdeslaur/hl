package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/internal/spec"
)

func statusSpec() *spec.Spec {
	return &spec.Spec{
		Hosts: map[string]spec.Host{
			"pi01": {Services: []string{"media", "site"}},
			"pi02": {Services: []string{"exitnode"}},
		},
		Services: map[string]json.RawMessage{"media": nil, "site": nil, "exitnode": nil, "idle": nil},
	}
}

func TestServiceScopes(t *testing.T) {
	s := statusSpec()
	got, err := serviceScopes(s, []string{"media", "exitnode", "media"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"pi01": {"media"}, "pi02": {"exitnode"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("serviceScopes = %v, want %v", got, want)
	}

	// A host, a name the spec lacks and a service no host runs.
	for _, arg := range []string{"pi01", "nope", "idle"} {
		if _, err := serviceScopes(s, []string{arg}); err == nil {
			t.Errorf("serviceScopes(%q) succeeded", arg)
		}
	}
}

func TestHostScopes(t *testing.T) {
	s := statusSpec()
	got, err := hostScopes(s, []string{"pi01"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"pi01": {bundle.ScopeHost, "media", "site"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("hostScopes = %v, want %v", got, want)
	}

	for _, arg := range []string{"media", "nope"} {
		if _, err := hostScopes(s, []string{arg}); err == nil {
			t.Errorf("hostScopes(%q) succeeded", arg)
		}
	}
}
