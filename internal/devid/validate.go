package devid

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"

	"github.com/google/go-tpm/legacy/tpm2"
)

// parseCertificate parses certPEM, which must hold one certificate and
// nothing else: the server would trust any other one in it.
func parseCertificate(certPEM []byte) (*x509.Certificate, error) {
	// pem.Decode skips what comes before the first block it can read.
	data := bytes.TrimSpace(certPEM)
	b, rest := pem.Decode(data)
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("not a PEM certificate")
	}
	if !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) || bytes.Count(data, []byte("-----BEGIN")) != 1 ||
		len(b.Headers) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("the PEM holds more than the certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

// ParseLeaf parses a certificate the server can list as trusted: one alone,
// which can't sign others. The server trusts each as a root, so one that can
// would let its host enroll agents of its own.
func ParseLeaf(certPEM []byte) (*x509.Certificate, error) {
	cert, err := parseCertificate(certPEM)
	if err != nil {
		return nil, err
	}
	// Older versions have no extensions to say what the certificate may do,
	// and crypto/x509 lets them sign others.
	if cert.Version != 3 {
		return nil, fmt.Errorf("the certificate can sign others: it is X.509 version %d, not 3", cert.Version)
	}
	if cert.IsCA || cert.KeyUsage&(x509.KeyUsageCertSign|x509.KeyUsageCRLSign) != 0 {
		return nil, fmt.Errorf("the certificate can sign others: it is a CA's")
	}
	return cert, nil
}

// Validate checks that c, which a host returned for r, is shaped as Provision
// or ProvisionX509Pop makes it, and returns its certificate. It can't tell
// whether the key really is in the host's TPM.
func Validate(r Request, c *Credential) (*x509.Certificate, error) {
	cert, err := ParseLeaf(c.Certificate)
	if err != nil {
		return nil, err
	}
	if cert.BasicConstraintsValid || cert.KeyUsage != x509.KeyUsageDigitalSignature {
		return nil, fmt.Errorf("the certificate isn't for digital signatures alone")
	}
	if cert.Subject.CommonName != r.CommonName || cert.Issuer.CommonName != r.CommonName {
		return nil, fmt.Errorf("the certificate is for %q, issued by %q, not %q's own", cert.Subject.CommonName, cert.Issuer.CommonName, r.CommonName)
	}
	// CheckSignatureFrom would want a CA.
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		return nil, fmt.Errorf("the certificate isn't signed by its own key: %w", err)
	}

	if r.X509Pop {
		if len(c.Public) > 0 || len(c.Private) > 0 {
			return nil, fmt.Errorf("an x509pop certificate came with a TPM key")
		}
		return cert, nil
	}
	if len(c.Public) == 0 || len(c.Private) == 0 {
		return nil, fmt.Errorf("the certificate came without its whole TPM key")
	}
	if err := validatePublic(c.Public, cert); err != nil {
		return nil, fmt.Errorf("the TPM key's public area: %w", err)
	}
	return cert, nil
}

// validatePublic checks that pub is the public area of a key made from
// KeyTemplate, and that the key is cert's.
func validatePublic(pub []byte, cert *x509.Certificate) error {
	area, err := tpm2.DecodePublic(pub)
	if err != nil {
		return err
	}
	if area.Type != tpm2.AlgECC || area.ECCParameters == nil {
		return fmt.Errorf("not an ECC key")
	}
	// The template with the key's point is the whole area, byte for byte.
	want := KeyTemplate()
	want.ECCParameters.Point = area.ECCParameters.Point
	wantPub, err := want.Encode()
	if err != nil {
		return err
	}
	if !bytes.Equal(pub, wantPub) {
		return fmt.Errorf("not made from the DevID key's template")
	}
	key, err := area.Key()
	if err != nil {
		return err
	}
	if k, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !k.Equal(key) {
		return fmt.Errorf("not the certificate's key")
	}
	return nil
}
