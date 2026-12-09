package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/wire"
)

func TestSavePublicKeys(t *testing.T) {
	dir := t.TempDir()
	key := "WIAVJVKsQ2xTzD4BA0K1GtBOFMGkdktNDCVfRHh4mx0="
	reps := []*wire.Report{nil, {Scope: "host", PublicKeys: map[string]string{"wireguard/relay.pub": key}}}

	var out bytes.Buffer
	if err := savePublicKeys(dir, nil, &out, reps); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "wireguard", "relay.pub"))
	if err != nil || string(got) != key+"\n" {
		t.Fatalf("wireguard/relay.pub = %q, %v; want the key", got, err)
	}
	if !strings.Contains(out.String(), "wrote wireguard/relay.pub") {
		t.Errorf("output %q doesn't say it wrote the key", out.String())
	}

	// The same key again changes nothing and says nothing.
	out.Reset()
	if err := savePublicKeys(dir, nil, &out, reps); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("an unchanged key printed %q", out.String())
	}

	outside := []*wire.Report{{PublicKeys: map[string]string{"../escape.pub": key}}}
	if err := savePublicKeys(dir, nil, &out, outside); err == nil {
		t.Error("a key outside the spec was written")
	}
}
