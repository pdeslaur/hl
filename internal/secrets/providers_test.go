package secrets

import (
	"context"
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

func TestProvidersBatchByProvider(t *testing.T) {
	var opCalls, envCalls [][]string
	p := Providers{"op": fake{&opCalls}, "env": fake{&envCalls}}
	got, err := p.ResolveAll(context.Background(), []Ref{
		{Provider: "op", Ref: "op://v/i/a"},
		{Provider: "env", Ref: "B"},
		{Provider: "op", Ref: "op://v/i/c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(opCalls) != 1 || strings.Join(opCalls[0], ",") != "op://v/i/a,op://v/i/c" {
		t.Errorf("op calls = %v, want one with both op references", opCalls)
	}
	if len(envCalls) != 1 || strings.Join(envCalls[0], ",") != "B" {
		t.Errorf("env calls = %v, want one with B", envCalls)
	}
	want := map[Ref]string{
		{Provider: "op", Ref: "op://v/i/a"}: "a/i/v//:po",
		{Provider: "env", Ref: "B"}:         "B",
		{Provider: "op", Ref: "op://v/i/c"}: "c/i/v//:po",
	}
	if len(got) != len(want) {
		t.Errorf("resolved = %v, want %v", got, want)
	}
	for r, v := range want {
		if got[r] != v {
			t.Errorf("resolved[%v] = %q, want %q", r, got[r], v)
		}
	}
}

func TestProvidersRejectsUnknownProvider(t *testing.T) {
	var calls [][]string
	p := Providers{"op": fake{&calls}}
	_, err := p.ResolveAll(context.Background(), []Ref{
		{Provider: "op", Ref: "op://v/i/a"},
		{Provider: "sops", Ref: "secrets/x"},
	})
	if err == nil || !strings.Contains(err.Error(), `no provider "sops"`) {
		t.Errorf("err = %v, want the unknown provider named", err)
	}
	if len(calls) != 0 {
		t.Errorf("a provider was called before every secret was checked: %v", calls)
	}
}

// fixed resolves references to the values it holds.
type fixed map[string]string

func (f fixed) ResolveAll(context.Context, []string) (map[string]string, error) {
	return f, nil
}

func TestProvidersRejectsEmptyValues(t *testing.T) {
	env := map[string]string{"TOKEN": "s3cret", "B": "", "A": ""}
	p := Providers{
		"op":  fixed{"op://v/i/full": "hunter2", "op://v/i/empty": ""},
		"env": Env{Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }},
	}
	got, err := p.ResolveAll(context.Background(), []Ref{
		{Provider: "op", Ref: "op://v/i/full"},
		{Provider: "op", Ref: "op://v/i/empty"},
		{Provider: "env", Ref: "TOKEN"},
		{Provider: "env", Ref: "B"},
		{Provider: "env", Ref: "A"},
	})
	want := "resolving secrets: [env A env B op op://v/i/empty] are empty"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if got != nil {
		t.Errorf("resolved = %v, want no values", got)
	}
}

func TestEnv(t *testing.T) {
	env := map[string]string{"TOKEN": "s3cret", "EMPTY": ""}
	e := Env{Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}

	got, err := e.ResolveAll(context.Background(), []string{"TOKEN", "EMPTY"})
	if err != nil {
		t.Fatal(err)
	}
	if got["TOKEN"] != "s3cret" || got["EMPTY"] != "" || len(got) != 2 {
		t.Errorf("resolved = %v", got)
	}

	_, err = e.ResolveAll(context.Background(), []string{"TOKEN", "MISSING", "ALSO"})
	if err == nil || !strings.Contains(err.Error(), "[MISSING ALSO]") {
		t.Errorf("err = %v, want both unset variables named", err)
	}
}
