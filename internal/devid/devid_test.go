package devid

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"testing"

	"github.com/google/go-tpm-tools/simulator"
	"github.com/google/go-tpm/legacy/tpm2"
)

func newTPM(t *testing.T) io.ReadWriter {
	t.Helper()
	sim, err := simulator.Get()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sim.Close() })
	return sim
}

func parse(t *testing.T, c *Credential) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode(c.Certificate)
	if b == nil || b.Type != "CERTIFICATE" {
		t.Fatalf("not a PEM certificate: %q", c.Certificate)
	}
	cert, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestProvisionSelfSignsWithTheTPMKey(t *testing.T) {
	rw := newTPM(t)
	c, err := Provision(rw, Request{CommonName: "pi01"})
	if err != nil {
		t.Fatal(err)
	}
	cert := parse(t, c)

	// CheckSignatureFrom would want a CA; the DevID is a leaf.
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		t.Errorf("certificate isn't signed by its own key: %v", err)
	}
	if cert.Subject.CommonName != "pi01" || cert.Issuer.CommonName != "pi01" {
		t.Errorf("subject %q, issuer %q; want pi01", cert.Subject, cert.Issuer)
	}
	if !cert.NotAfter.Equal(NotAfter) {
		t.Errorf("NotAfter %v, want %v", cert.NotAfter, NotAfter)
	}

	area, err := tpm2.DecodePublic(c.Public)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := area.Key()
	if err != nil {
		t.Fatal(err)
	}
	if !cert.PublicKey.(*ecdsa.PublicKey).Equal(pk) {
		t.Error("the certificate's key isn't the TPM key")
	}
	want := KeyTemplate().Attributes
	if area.Attributes != want {
		t.Errorf("key attributes %v, want %v", area.Attributes, want)
	}
}

// spireSRKTemplate is SPIRE's own template for the SRK, written out from
// SRKTemplateHighECC in pkg/agent/plugin/nodeattestor/tpmdevid/tpmutil/signingkey.go
// (v1.16.0): go-tpm-tools' client.SRKTemplateECC with an empty point. Don't
// derive it from SRKTemplate, which the tests check against it.
func spireSRKTemplate() tpm2.Public {
	return tpm2.Public{
		Type:    tpm2.AlgECC,
		NameAlg: tpm2.AlgSHA256,
		Attributes: tpm2.FlagFixedTPM | tpm2.FlagFixedParent | tpm2.FlagSensitiveDataOrigin |
			tpm2.FlagUserWithAuth | tpm2.FlagNoDA | tpm2.FlagRestricted | tpm2.FlagDecrypt,
		ECCParameters: &tpm2.ECCParams{
			Symmetric: &tpm2.SymScheme{Alg: tpm2.AlgAES, KeyBits: 128, Mode: tpm2.AlgCFB},
			CurveID:   tpm2.CurveNISTP256,
			Point:     tpm2.ECPoint{XRaw: []byte{}, YRaw: []byte{}},
		},
	}
}

// TestSRKTemplateIsSPIREs compares the encoded templates, which also catches a
// difference that a TPM would tolerate.
func TestSRKTemplateIsSPIREs(t *testing.T) {
	got, err := SRKTemplate().Encode()
	if err != nil {
		t.Fatal(err)
	}
	want, err := spireSRKTemplate().Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("SRKTemplate encodes to %x, want SPIRE's %x", got, want)
	}
}

// TestAgentLoadsTheBlobs loads the key as SPIRE's agent does: under an SRK it
// creates from its own template with an auth value of its own, then signs.
func TestAgentLoadsTheBlobs(t *testing.T) {
	rw := newTPM(t)
	c, err := Provision(rw, Request{CommonName: "pi02"})
	if err != nil {
		t.Fatal(err)
	}
	cert := parse(t, c)

	srk, _, err := tpm2.CreatePrimary(rw, tpm2.HandleOwner, tpm2.PCRSelection{}, "", "agent-srk-auth", spireSRKTemplate())
	if err != nil {
		t.Fatal(err)
	}
	defer tpm2.FlushContext(rw, srk)
	key, _, err := tpm2.Load(rw, srk, "agent-srk-auth", c.Public, c.Private)
	if err != nil {
		t.Fatalf("loading the blobs: %v", err)
	}
	defer tpm2.FlushContext(rw, key)

	digest := sha256.Sum256([]byte("challenge"))
	sig, err := tpm2.Sign(rw, key, "", digest[:], nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ecdsa.Verify(cert.PublicKey.(*ecdsa.PublicKey), digest[:], sig.ECC.R, sig.ECC.S) {
		t.Error("the loaded key's signature doesn't verify with the certificate")
	}
}

func TestProvisionMakesADifferentKeyEachTime(t *testing.T) {
	rw := newTPM(t)
	a, err := Provision(rw, Request{CommonName: "pi01"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Provision(rw, Request{CommonName: "pi01"})
	if err != nil {
		t.Fatal(err)
	}
	if parse(t, a).PublicKey.(*ecdsa.PublicKey).Equal(parse(t, b).PublicKey) {
		t.Error("two provisions made the same key")
	}
}

func TestProvisionNeedsACommonName(t *testing.T) {
	if _, err := Provision(newTPM(t), Request{}); err == nil {
		t.Error("provisioned a DevID without a common name")
	}
}

func TestFingerprint(t *testing.T) {
	c, err := Provision(newTPM(t), Request{CommonName: "pi01"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Fingerprint(c.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%x", sha1.Sum(parse(t, c).Raw)); got != want {
		t.Errorf("fingerprint %s, want %s", got, want)
	}
	if _, err := Fingerprint([]byte("not a certificate")); err == nil {
		t.Error("fingerprinted something that isn't a certificate")
	}
}
