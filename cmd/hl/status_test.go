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
			"pi01": {Services: []string{"media", "site"}},
			"pi02": {Services: []string{"exitnode"}},
		},
		Services: map[string]json.RawMessage{"media": nil, "site": nil, "exitnode": nil, "idle": nil},
	}
	got, err := scopes(s, []string{"media", "pi01", "exitnode"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"pi01": {"media", bundle.ScopeHost, "site"},
		"pi02": {"exitnode"},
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
