package secrets

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
)

// fake resolves every reference to its own reverse, recording each call.
type fake struct{ calls *[][]string }

func (f fake) ResolveAll(_ context.Context, refs []string) (map[string]string, error) {
	*f.calls = append(*f.calls, refs)
	out := map[string]string{}
	for _, r := range refs {
		b := []byte(r)
		slices.Reverse(b)
		out[r] = string(b)
	}
	return out, nil
}

func TestProvidersBatchByScheme(t *testing.T) {
	var opCalls, envCalls [][]string
	p := Providers{"op": fake{&opCalls}, "env": fake{&envCalls}}
	got, err := p.ResolveAll(context.Background(), []string{"op://v/i/a", "env://B", "op://v/i/c"})
	if err != nil {
		t.Fatal(err)
	}
	if len(opCalls) != 1 || strings.Join(opCalls[0], ",") != "op://v/i/a,op://v/i/c" {
		t.Errorf("op calls = %v, want one with both op references", opCalls)
	}
	if len(envCalls) != 1 || strings.Join(envCalls[0], ",") != "env://B" {
		t.Errorf("env calls = %v, want one with env://B", envCalls)
	}
	if keys := slices.Sorted(maps.Keys(got)); strings.Join(keys, ",") != "env://B,op://v/i/a,op://v/i/c" || got["env://B"] != "B//:vne" {
		t.Errorf("resolved = %v", got)
	}
}

func TestProvidersRejects(t *testing.T) {
	var calls [][]string
	p := Providers{"op": fake{&calls}}
	for ref, want := range map[string]string{
		"vault/item/field": "names no provider",
		"sops://secrets/x": `no provider "sops"`,
	} {
		_, err := p.ResolveAll(context.Background(), []string{"op://v/i/a", ref})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", ref, err, want)
		}
	}
	if len(calls) != 0 {
		t.Errorf("a provider was called before every reference was checked: %v", calls)
	}
}

func TestEnv(t *testing.T) {
	env := map[string]string{"TOKEN": "s3cret", "EMPTY": ""}
	e := Env{Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}

	got, err := e.ResolveAll(context.Background(), []string{"env://TOKEN", "env://EMPTY"})
	if err != nil {
		t.Fatal(err)
	}
	if got["env://TOKEN"] != "s3cret" || got["env://EMPTY"] != "" || len(got) != 2 {
		t.Errorf("resolved = %v", got)
	}

	_, err = e.ResolveAll(context.Background(), []string{"env://TOKEN", "env://MISSING", "env://ALSO"})
	if err == nil || !strings.Contains(err.Error(), "[MISSING ALSO]") {
		t.Errorf("err = %v, want both unset variables named", err)
	}
}
