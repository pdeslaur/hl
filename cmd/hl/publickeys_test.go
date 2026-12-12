package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/wire"
)

func TestSavePublicKeys(t *testing.T) {
	dir := t.TempDir()
	key := "WIAVJVKsQ2xTzD4BA0K1GtBOFMGkdktNDCVfRHh4mx0="
	ms := []*deploy.Materialized{
		{Resolved: &wire.Resolved{Scope: "svc"}},
		{Resolved: &wire.Resolved{
			Scope:      "host",
			PublicKeys: []bundle.PublicKey{{Name: "wireguard/relay.pub", Kind: bundle.WireGuard, Path: "/etc/wireguard/wg0.key"}},
		}},
	}
	reps := []*wire.Report{nil, {Scope: "host", PublicKeys: map[string]string{"wireguard/relay.pub": key}}}

	var out bytes.Buffer
	if err := savePublicKeys(dir, nil, &out, ms, reps); err != nil {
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
	if err := savePublicKeys(dir, nil, &out, ms, reps); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("an unchanged key printed %q", out.String())
	}

	// An undeclared key is refused, even inside the spec directory.
	undeclared := []*wire.Report{nil, {Scope: "host", PublicKeys: map[string]string{"spire/devid/rasp04.next.pem": key}}}
	if err := savePublicKeys(dir, nil, &out, ms, undeclared); err == nil {
		t.Error("an undeclared key was written")
	}

	// A path outside the spec is refused even if declared.
	outsideMS := []*deploy.Materialized{{Resolved: &wire.Resolved{
		PublicKeys: []bundle.PublicKey{{Name: "../escape.pub", Kind: bundle.WireGuard}},
	}}}
	outside := []*wire.Report{{PublicKeys: map[string]string{"../escape.pub": key}}}
	if err := savePublicKeys(dir, nil, &out, outsideMS, outside); err == nil {
		t.Error("a key outside the spec was written")
	}

	// Malformed or newline-injected WireGuard values are refused.
	for _, bad := range []string{"not-base64", "AAAA", key + "\npackage homelab", " " + key} {
		badRep := []*wire.Report{nil, {Scope: "host", PublicKeys: map[string]string{"wireguard/relay.pub": bad}}}
		if err := savePublicKeys(dir, nil, &out, ms, badRep); err == nil {
			t.Errorf("invalid wireguard key %q was accepted", bad)
		}
	}
}
