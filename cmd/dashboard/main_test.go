package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSpec(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	open := write("open.json", `{"port": 9450}`)
	signIn := write("sign-in.json", `{"auth": {"issuer": "https://id.example.com", "clientID": "c"}}`)

	for _, tc := range []struct {
		name       string
		cfg        config
		auth, fail bool
	}{
		{"without sign-in", config{Spec: open}, false, false},
		{"sign-in", config{Spec: open, SignInSpec: signIn}, true, false},
		{"sign-in without auth", config{Spec: open, SignInSpec: open}, false, true},
		{"sign-in without its spec", config{Spec: open, SignInSpec: filepath.Join(dir, "none.json")}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := tc.cfg.loadSpec()
			if (err != nil) != tc.fail {
				t.Fatalf("error = %v, want one: %t", err, tc.fail)
			}
			if err == nil && (spec.Auth != nil) != tc.auth {
				t.Errorf("auth = %+v, want it: %t", spec.Auth, tc.auth)
			}
		})
	}
}
