package main

import (
	"context"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/secrets"
)

// countingResolver resolves every reference to its own name, counting calls.
type countingResolver struct{ calls *int }

func (c countingResolver) ResolveAll(_ context.Context, refs []string) (map[string]string, error) {
	*c.calls++
	out := map[string]string{}
	for _, r := range refs {
		out[r] = r
	}
	return out, nil
}

func TestMaterializeByHost(t *testing.T) {
	var calls int
	d := &deploy.Deployer{Secrets: secrets.Providers{"op": countingResolver{&calls}}}
	withSecret := func(host, scope string) *bundle.Bundle {
		return &bundle.Bundle{Host: host, Scope: scope, Files: []bundle.File{{
			Path:  "/etc/" + scope,
			Owner: "root",
			Mode:  0o600,
			Parts: []bundle.Part{{Secret: &bundle.Secret{Provider: "op", Ref: "op://Lab/Secrets/" + host}}},
		}}}
	}
	targets := map[string][]*bundle.Bundle{
		"pi01": {withSecret("pi01", "a"), withSecret("pi01", "b")},
		"pi02": {withSecret("pi02", "c")},
	}

	byHost, err := materializeByHost(context.Background(), d, []string{"pi01", "pi02"}, targets)
	if err != nil {
		t.Fatal(err)
	}
	// One call for every host, so 1Password asks for approval once.
	if calls != 1 {
		t.Errorf("resolved secrets with %d calls, want 1", calls)
	}
	for h, bs := range targets {
		ms := byHost[h]
		if len(ms) != len(bs) {
			t.Fatalf("%s has %d bundles, want %d", h, len(ms), len(bs))
		}
		for i, m := range ms {
			if m.Resolved.Host != h || m.Resolved.Scope != bs[i].Scope {
				t.Errorf("%s's bundle %d is %s on %s, want %s", h, i, m.Resolved.Scope, m.Resolved.Host, bs[i].Scope)
			}
		}
	}
}
