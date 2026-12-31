// Package devid provisions a host's DevID for SPIRE's tpm_devid node
// attestor: a signing key made in the TPM, which never leaves it, and a
// certificate the key signs for itself. The server lists the certificate as
// trusted, so there is no CA key to keep.
package devid

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"time"

	"github.com/google/go-tpm/legacy/tpm2"
	"github.com/google/go-tpm/tpmutil"
)

// Request names the DevID to make.
type Request struct {
	CommonName string `json:"commonName"`
	// X509Pop makes a key on disk for x509pop instead, on a host without a
	// TPM.
	X509Pop bool `json:"x509pop,omitempty"`
}

// Credential is what SPIRE's agent needs to attest with a DevID.
type Credential struct {
	// Certificate is the self-signed DevID certificate, in PEM.
	Certificate []byte `json:"certificate"`
	// Public and Private are the key's public area and its private part,
	// encrypted to the TPM's storage root key: the agent loads them, and they
	// are useless with any other TPM. An x509pop certificate has neither.
	Public  []byte `json:"public,omitempty"`
	Private []byte `json:"private,omitempty"`
}

// NotAfter is RFC 5280's "no well-defined expiration date": the server checks
// the certificate's validity at every attestation, and a new certificate is a
// new agent ID.
var NotAfter = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

// SRKTemplate is the high-range ECC storage root key the agent recreates to
// load the DevID key under (H-2 in the TCG EK Credential Profile): SPIRE's
// tpmutil.SRKTemplateHighECC.
func SRKTemplate() tpm2.Public {
	return tpm2.Public{
		Type:       tpm2.AlgECC,
		NameAlg:    tpm2.AlgSHA256,
		Attributes: tpm2.FlagStorageDefault | tpm2.FlagNoDA,
		ECCParameters: &tpm2.ECCParams{
			Symmetric: &tpm2.SymScheme{Alg: tpm2.AlgAES, KeyBits: 128, Mode: tpm2.AlgCFB},
			CurveID:   tpm2.CurveNISTP256,
		},
	}
}

// KeyTemplate is the DevID key: ECDSA P-256 with SHA-256, made in the TPM
// and bound to it and to the SRK. The server checks none of these
// attributes, so they are what keeps the key in this TPM.
func KeyTemplate() tpm2.Public {
	return tpm2.Public{
		Type:    tpm2.AlgECC,
		NameAlg: tpm2.AlgSHA256,
		Attributes: tpm2.FlagSign | tpm2.FlagFixedTPM | tpm2.FlagFixedParent |
			tpm2.FlagSensitiveDataOrigin | tpm2.FlagUserWithAuth,
		ECCParameters: &tpm2.ECCParams{
			Sign:    &tpm2.SigScheme{Alg: tpm2.AlgECDSA, Hash: tpm2.AlgSHA256},
			CurveID: tpm2.CurveNISTP256,
		},
	}
}

// Provision makes a DevID key in the TPM and a certificate for commonName
// signed by it.
func Provision(rw io.ReadWriter, r Request) (*Credential, error) {
	if r.CommonName == "" {
		return nil, fmt.Errorf("the DevID needs a common name")
	}
	srk, _, err := tpm2.CreatePrimary(rw, tpm2.HandleOwner, tpm2.PCRSelection{}, "", "", SRKTemplate())
	if err != nil {
		return nil, fmt.Errorf("creating the storage root key: %w", err)
	}
	defer tpm2.FlushContext(rw, srk)

	priv, pub, _, _, _, err := tpm2.CreateKey(rw, srk, tpm2.PCRSelection{}, "", "", KeyTemplate())
	if err != nil {
		return nil, fmt.Errorf("creating the DevID key: %w", err)
	}
	key, _, err := tpm2.Load(rw, srk, "", pub, priv)
	if err != nil {
		return nil, fmt.Errorf("loading the DevID key: %w", err)
	}
	defer tpm2.FlushContext(rw, key)

	area, err := tpm2.DecodePublic(pub)
	if err != nil {
		return nil, err
	}
	pk, err := area.Key()
	if err != nil {
		return nil, err
	}

	cert, err := selfSign(r.CommonName, &signer{rw: rw, key: key, pub: pk})
	if err != nil {
		return nil, fmt.Errorf("self-signing the DevID certificate: %w", err)
	}
	return &Credential{
		Certificate: cert,
		Public:      pub,
		Private:     priv,
	}, nil
}

// selfSign returns a PEM certificate for commonName, signed by its own key.
func selfSign(commonName string, key crypto.Signer) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	// CreateCertificate checks the signature, which may come from a TPM,
	// against the public key.
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// signer signs digests with a key loaded in the TPM.
type signer struct {
	rw  io.ReadWriter
	key tpmutil.Handle
	pub crypto.PublicKey
}

func (s *signer) Public() crypto.PublicKey { return s.pub }

func (s *signer) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if _, ok := s.pub.(*ecdsa.PublicKey); !ok || opts.HashFunc() != crypto.SHA256 {
		return nil, fmt.Errorf("the DevID key signs SHA-256 digests with ECDSA")
	}
	sig, err := tpm2.Sign(s.rw, s.key, "", digest, nil, nil)
	if err != nil {
		return nil, err
	}
	if sig.ECC == nil {
		return nil, fmt.Errorf("the TPM returned a %v signature", sig.Alg)
	}
	return asn1.Marshal(struct{ R, S *big.Int }{sig.ECC.R, sig.ECC.S})
}

// Fingerprint is the hex SHA-1 of the certificate's DER: the last segment of
// the agent's SPIFFE ID, spiffe://<trust domain>/spire/agent/tpm_devid/<fingerprint>.
func Fingerprint(certPEM []byte) (string, error) {
	cert, err := parseCertificate(certPEM)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha1.Sum(cert.Raw)), nil
}
