package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pdeslaur/hl/internal/devid"
)

func TestSaveDevID(t *testing.T) {
	r := devid.Request{CommonName: "srv01", X509Pop: true}
	c, err := devid.ProvisionX509Pop(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}

	// The host's DevID until now, which x509pop would replace, removing two of
	// its files.
	base := filepath.Join(t.TempDir(), "devid", "srv01")
	if err := os.Mkdir(filepath.Dir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range devIDPaths(base) {
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, bad := range map[string]struct {
		r devid.Request
		c devid.Credential
	}{
		"second certificate": {r, devid.Credential{Certificate: slices.Concat(c.Certificate, c.Certificate)}},
		"another host's":     {devid.Request{CommonName: "srv02", X509Pop: true}, *c},
		"no TPM key":         {devid.Request{CommonName: "srv01"}, *c},
	} {
		if _, err := saveDevID(base, bad.r, &bad.c); err == nil {
			t.Errorf("%s: saved", name)
		}
		for _, p := range devIDPaths(base) {
			if got, err := os.ReadFile(p); err != nil || string(got) != "old" {
				t.Errorf("%s: %s = %q, %v; want it untouched", name, filepath.Base(p), got, err)
			}
		}
		fresh := filepath.Join(t.TempDir(), "devid", "srv01")
		if _, err := saveDevID(fresh, bad.r, &bad.c); err == nil {
			t.Errorf("%s: saved", name)
		}
		if _, err := os.Stat(filepath.Dir(fresh)); !os.IsNotExist(err) {
			t.Errorf("%s: made the DevID directory: %v", name, err)
		}
	}

	fp, err := saveDevID(base, r, c)
	if err != nil {
		t.Fatal(err)
	}
	if want, err := devid.Fingerprint(c.Certificate); err != nil || fp != want {
		t.Errorf("fingerprint %s, want %s (%v)", fp, want, err)
	}
	if got, err := os.ReadFile(base + ".pem"); err != nil || string(got) != string(c.Certificate) {
		t.Errorf("srv01.pem = %q, %v; want the certificate", got, err)
	}
	for _, p := range devIDPaths(base)[1:] {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is left from the DevID: %v", filepath.Base(p), err)
		}
	}
}
