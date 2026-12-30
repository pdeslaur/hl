package compile

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestServiceRefusesAgentCertificates checks that the SPIRE server's service
// doesn't compile with a host's saved certificate that can sign others or
// comes with more, and that the spec still loads: hl host devid --replace
// loads it to replace the certificate.
func TestServiceRefusesAgentCertificates(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "rogue"},
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	header := func(leaf []byte) []byte {
		b, _ := pem.Decode(leaf)
		b.Headers = map[string]string{"a": "b"}
		return pem.EncodeToMemory(b)
	}

	lab := filepath.Join("..", "..", "testdata", "lab")
	for _, tc := range []struct {
		name, file string
		edit       func(leaf []byte) []byte
		want       []string
	}{
		{"current DevID", "pi01.pem", func([]byte) []byte { return ca },
			[]string{"host pi01: identity.devid", "can sign others", "hl host devid --replace pi01"}},
		{"next DevID", "pi01.next.pem", func([]byte) []byte { return ca },
			[]string{"host pi01: identity.next", "can sign others", "hl host devid --next --replace pi01"}},
		{"x509pop", "relay.pem", func([]byte) []byte { return ca },
			[]string{"host relay: identity.x509pop", "can sign others", "hl host devid --replace relay"}},
		{"second certificate", "pi01.pem", func(leaf []byte) []byte { return slices.Concat(leaf, ca) },
			[]string{"host pi01: identity.devid", "more than the certificate"}},
		{"leading data", "pi01.next.pem", func(leaf []byte) []byte { return slices.Concat([]byte("x\n"), leaf) },
			[]string{"host pi01: identity.next", "more than the certificate"}},
		{"trailing data", "relay.pem", func(leaf []byte) []byte { return slices.Concat(leaf, []byte("x\n")) },
			[]string{"host relay: identity.x509pop", "more than the certificate"}},
		{"PEM headers", "relay.pem", header,
			[]string{"host relay: identity.x509pop", "more than the certificate"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(lab)); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "spire", "devid", tc.file)
			leaf, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, tc.edit(leaf), 0o644); err != nil {
				t.Fatal(err)
			}
			s := loadSpec(t, dir)
			_, err = Service(s, s.IdentityServer())
			if err == nil {
				t.Fatal("the SPIRE server compiled")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q doesn't contain %q", err, want)
				}
			}
		})
	}
}
