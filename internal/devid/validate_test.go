package devid

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-tpm/legacy/tpm2"
)

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func certPEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// sign returns a certificate for pi01 as hl makes them, changed by edit, for
// key and signed by signer.
func sign(t *testing.T, key, signer *ecdsa.PrivateKey, edit func(c *x509.Certificate)) []byte {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pi01"},
		NotAfter:     NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	if edit != nil {
		edit(tmpl)
	}
	// The parent only gives the issuer: signer needn't be its key.
	der, err := x509.CreateCertificate(rand.Reader, tmpl, &x509.Certificate{Subject: tmpl.Subject}, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return certPEM(der)
}

// version1 returns a self-signed X.509 version 1 certificate for pi01, which
// x509.CreateCertificate can't make.
func version1(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	marshal := func(v any) []byte {
		der, err := asn1.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	v3, _ := pem.Decode(sign(t, key, key, nil))
	c, err := x509.ParseCertificate(v3.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	alg := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}
	type validity struct{ NotBefore, NotAfter asn1.RawValue }
	tbs := marshal(struct {
		Serial   *big.Int
		Alg      pkix.AlgorithmIdentifier
		Issuer   asn1.RawValue
		Validity validity
		Subject  asn1.RawValue
		Key      asn1.RawValue
	}{
		Serial: big.NewInt(1),
		Alg:    alg,
		Issuer: asn1.RawValue{FullBytes: c.RawIssuer},
		Validity: validity{
			asn1.RawValue{Tag: asn1.TagUTCTime, Bytes: []byte("250101000000Z")},
			asn1.RawValue{Tag: asn1.TagGeneralizedTime, Bytes: []byte("99991231235959Z")},
		},
		Subject: asn1.RawValue{FullBytes: c.RawSubject},
		Key:     asn1.RawValue{FullBytes: c.RawSubjectPublicKeyInfo},
	})
	digest := sha256.Sum256(tbs)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return certPEM(marshal(struct {
		TBS asn1.RawValue
		Alg pkix.AlgorithmIdentifier
		Sig asn1.BitString
	}{asn1.RawValue{FullBytes: tbs}, alg, asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}}))
}

// publicArea returns key's public area, as a TPM makes it from KeyTemplate,
// changed by edit.
func publicArea(t *testing.T, key *ecdsa.PrivateKey, edit func(p *tpm2.Public)) []byte {
	t.Helper()
	p := KeyTemplate()
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	p.ECCParameters.Point = tpm2.ECPoint{XRaw: pub[1:33], YRaw: pub[33:]}
	if edit != nil {
		edit(&p)
	}
	b, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func isCA(c *x509.Certificate) {
	c.BasicConstraintsValid, c.IsCA = true, true
	c.KeyUsage |= x509.KeyUsageCertSign
}

func TestValidateAcceptsWhatHLMakes(t *testing.T) {
	r := Request{CommonName: "pi01"}
	rw := newTPM(t)
	// Several keys, as their coordinates' encodings may differ.
	for range 5 {
		c, err := Provision(rw, r)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := Validate(r, c)
		if err != nil {
			t.Fatalf("refused a DevID: %v", err)
		}
		if !bytes.Equal(certPEM(cert.Raw), c.Certificate) {
			t.Error("the validated certificate isn't the DevID's")
		}
	}

	r.X509Pop = true
	c, err := ProvisionX509Pop(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(r, c); err != nil {
		t.Errorf("refused an x509pop certificate: %v", err)
	}
}

// TestParseLeaf checks that what ParseLeaf refuses for signing others does, as
// a root, and that what it accepts doesn't.
func TestParseLeaf(t *testing.T) {
	key := newKey(t)
	for _, tc := range []struct {
		name  string
		cert  []byte
		signs bool
	}{
		{"leaf", sign(t, key, key, nil), false},
		{"CA", sign(t, key, key, isCA), true},
		{"CA without key usage", sign(t, key, key, func(c *x509.Certificate) { isCA(c); c.KeyUsage = 0 }), true},
		{"version 1", version1(t, key), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := parse(t, &Credential{Certificate: tc.cert})
			childDER, err := x509.CreateCertificate(rand.Reader,
				&x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "rogue"}, NotAfter: NotAfter},
				&x509.Certificate{Subject: root.Subject, RawSubject: root.RawSubject}, &newKey(t).PublicKey, key)
			if err != nil {
				t.Fatal(err)
			}
			child, err := x509.ParseCertificate(childDER)
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(root)
			_, err = child.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
			if signs := err == nil; signs != tc.signs {
				t.Fatalf("a child verifies: %v (%v), want %v", signs, err, tc.signs)
			}

			_, err = ParseLeaf(tc.cert)
			if refused := err != nil; refused != tc.signs {
				t.Errorf("ParseLeaf = %v, want refused: %v", err, tc.signs)
			}
		})
	}
}

func TestCertificateMustBeAlone(t *testing.T) {
	key := newKey(t)
	leaf, ca := sign(t, key, key, nil), sign(t, key, key, isCA)
	b, _ := pem.Decode(leaf)
	for name, cert := range map[string][]byte{
		"second block":    slices.Concat(leaf, ca),
		"trailing data":   slices.Concat(leaf, []byte("x")),
		"leading data":    slices.Concat([]byte("x\n"), leaf),
		"malformed first": slices.Concat([]byte("-----BEGIN CERTIFICATE-----\n!\n-----END CERTIFICATE-----\n"), leaf),
		"headers":         pem.EncodeToMemory(&pem.Block{Type: b.Type, Headers: map[string]string{"a": "b"}, Bytes: b.Bytes}),
		"another type":    pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: b.Bytes}),
		"malformed DER":   certPEM([]byte("x")),
		"trailing DER":    certPEM(append(slices.Clone(b.Bytes), 0)),
		"nothing":         nil,
	} {
		if _, err := Fingerprint(cert); err == nil {
			t.Errorf("%s: fingerprinted", name)
		}
		if _, err := ParseLeaf(cert); err == nil {
			t.Errorf("%s: parsed as a leaf", name)
		}
	}
	if _, err := ParseLeaf(slices.Concat([]byte("\n"), leaf, []byte("\n"))); err != nil {
		t.Errorf("refused spaces around the certificate: %v", err)
	}
}

func TestValidateRefuses(t *testing.T) {
	key, other := newKey(t), newKey(t)
	leaf, pub, priv := sign(t, key, key, nil), publicArea(t, key, nil), []byte("priv")
	if _, err := Validate(Request{CommonName: "pi01"}, &Credential{leaf, pub, priv}); err != nil {
		t.Fatalf("refused the valid credential the others change: %v", err)
	}

	area := func(edit func(p *tpm2.Public)) *Credential {
		return &Credential{leaf, publicArea(t, key, edit), priv}
	}
	for _, tc := range []struct {
		name    string
		x509pop bool
		c       *Credential
		want    string
	}{
		{"CA", false, &Credential{sign(t, key, key, isCA), pub, priv}, "can sign others"},
		{"x509pop CA", true, &Credential{Certificate: sign(t, key, key, isCA)}, "can sign others"},
		{"version 1", true, &Credential{Certificate: version1(t, key)}, "can sign others"},
		{"second certificate", true, &Credential{Certificate: slices.Concat(leaf, leaf)}, "more than the certificate"},
		{"basic constraints", true, &Credential{Certificate: sign(t, key, key, func(c *x509.Certificate) { c.BasicConstraintsValid = true })}, "digital signatures alone"},
		{"no key usage", true, &Credential{Certificate: sign(t, key, key, func(c *x509.Certificate) { c.KeyUsage = 0 })}, "digital signatures alone"},
		{"another host", true, &Credential{Certificate: sign(t, key, key, func(c *x509.Certificate) { c.Subject.CommonName = "pi02" })}, `for "pi02"`},
		{"another key's signature", true, &Credential{Certificate: sign(t, key, other, nil)}, "own key"},
		{"x509pop with a TPM key", true, &Credential{leaf, pub, priv}, "came with a TPM key"},
		{"no public area", false, &Credential{Certificate: leaf, Private: priv}, "whole TPM key"},
		{"no private part", false, &Credential{Certificate: leaf, Public: pub}, "whole TPM key"},
		{"malformed public area", false, &Credential{leaf, []byte("x"), priv}, "public area"},
		{"trailing data in the public area", false, &Credential{leaf, append(slices.Clone(pub), 0), priv}, "template"},
		{"another key's public area", false, &Credential{leaf, publicArea(t, other, nil), priv}, "not the certificate's key"},
		{"key that can leave the TPM", false, area(func(p *tpm2.Public) { p.Attributes &^= tpm2.FlagFixedTPM }), "template"},
		{"another signing scheme", false, area(func(p *tpm2.Public) { p.ECCParameters.Sign.Hash = tpm2.AlgSHA1 }), "template"},
		{"another curve", false, area(func(p *tpm2.Public) { p.ECCParameters.CurveID = tpm2.CurveNISTP384 }), "template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Validate(Request{CommonName: "pi01", X509Pop: tc.x509pop}, tc.c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
