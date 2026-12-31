package devid

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProvisionX509Pop(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x509pop")
	before := time.Now()
	c, err := ProvisionX509Pop(dir, Request{CommonName: "srv01", X509Pop: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Public != nil || c.Private != nil {
		t.Error("an x509pop credential carries key blobs")
	}
	b, _ := pem.Decode(c.Certificate)
	cert, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "srv01" {
		t.Errorf("common name %q, want srv01", cert.Subject.CommonName)
	}
	// The certificate is backdated, so that the server accepts it even when
	// the host's clock runs ahead.
	if cert.NotBefore.After(before.Add(-30 * time.Minute)) {
		t.Errorf("valid from %v, want at least 30 minutes before %v", cert.NotBefore, before)
	}
	// The server trusts the certificate itself: it must verify against
	// itself alone.
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		t.Errorf("the certificate doesn't verify against itself: %v", err)
	}

	fp, err := Fingerprint(c.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fp+".key")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("no key named by the fingerprint: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode %v, want 0600", fi.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := pem.Decode(data)
	key, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !key.(*ecdsa.PrivateKey).PublicKey.Equal(cert.PublicKey) {
		t.Error("the key isn't the certificate's")
	}
}
