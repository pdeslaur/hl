package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
)

func TestScopes(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"rasp01": {Services: []string{"gatus", "pocketid"}},
			"rasp02": {Services: []string{"homeassistant"}},
		},
		Services: map[string]json.RawMessage{"gatus": nil, "pocketid": nil, "homeassistant": nil, "idle": nil},
	}
	got, err := scopes(s, []string{"gatus", "rasp01", "homeassistant"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"rasp01": {"gatus", bundle.ScopeHost, "pocketid"},
		"rasp02": {"homeassistant"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("scopes = %v, want %v", got, want)
	}

	for _, arg := range []string{"nope", "idle"} {
		if _, err := scopes(s, []string{arg}); err == nil {
			t.Errorf("scopes(%q) succeeded", arg)
		}
	}
}
