package devid

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// X509PopDir holds the keys of a host's x509pop certificates, named by
// their fingerprints, readable by root alone: the agent's unit passes the
// one it attests with to the agent as a credential.
const X509PopDir = "/etc/spire-agent/x509pop"

// X509PopKey returns the path of the key of the x509pop certificate whose
// fingerprint is fp.
func X509PopKey(fp string) string {
	return filepath.Join(X509PopDir, keyFile(fp))
}

// keyFile returns the name of the key's file, in the directory of the keys.
func keyFile(fp string) string {
	return fp + ".key"
}

// ProvisionX509Pop makes a key for SPIRE's x509pop node attestor on a host
// without a TPM, in dir, and a certificate for commonName it signs for
// itself: like a DevID, the server lists the certificate as trusted, so
// there is no CA key to keep. Only the key never leaving the host stands in
// for the TPM. It returns the certificate alone.
func ProvisionX509Pop(dir string, r Request) (*Credential, error) {
	if r.CommonName == "" {
		return nil, fmt.Errorf("the certificate needs a common name")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: r.CommonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("self-signing the certificate: %w", err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	fp, err := Fingerprint(cert)
	if err != nil {
		return nil, err
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, keyFile(fp))
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return nil, err
	}
	return &Credential{Certificate: cert}, nil
}
