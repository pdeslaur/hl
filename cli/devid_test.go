package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-tpm/legacy/tpm2"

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

// tpmCredential returns a DevID for host as its TPM makes them, but with a key
// made here and a private part that no TPM can load.
func tpmCredential(t *testing.T, host string) *devid.Credential {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		NotAfter:     devid.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	point, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	area := devid.KeyTemplate()
	area.ECCParameters.Point = tpm2.ECPoint{XRaw: point[1:33], YRaw: point[33:]}
	pub, err := area.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return &devid.Credential{
		Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		Public:      pub,
		Private:     []byte("private"),
	}
}

func TestSaveDevIDTPM(t *testing.T) {
	c := tpmCredential(t, "srv01")
	base := filepath.Join(t.TempDir(), "devid", "srv01")
	fp, err := saveDevID(base, devid.Request{CommonName: "srv01"}, c)
	if err != nil {
		t.Fatal(err)
	}
	if want, err := devid.Fingerprint(c.Certificate); err != nil || fp != want {
		t.Errorf("fingerprint %s, want %s (%v)", fp, want, err)
	}
	for ext, want := range map[string][]byte{".pem": c.Certificate, ".pub": c.Public, ".priv": c.Private} {
		if got, err := os.ReadFile(base + ext); err != nil || string(got) != string(want) {
			t.Errorf("srv01%s = %q, %v; want %q", ext, got, err, want)
		}
	}
}

// TestHostDevIDRefuses runs hl host devid where it must fail before connecting
// to the host, which doesn't exist.
func TestHostDevIDRefuses(t *testing.T) {
	oneService := filepath.Join("..", "examples", "01-one-service")
	devids := filepath.Join("..", "internal", "spec", "testdata", "devids")
	const x509pop = `package lab

hosts: pi: identity: attest: "x509pop"
`
	for _, tt := range []struct {
		name  string
		spec  string            // copied to a temporary directory
		files map[string]string // added to the spec
		args  []string
		// exists is the file the command must refuse to replace, under the
		// spec. Without one, it must fail with want.
		exists string
		want   string
	}{
		{name: "unknown host", spec: oneService, args: []string{"nope"}, want: `no host "nope" (hosts: [pi])`},

		// A certificate without its key only loads for x509pop.
		{name: "whole DevID", spec: oneService, files: map[string]string{
			"spire/devid/pi.pem": "old", "spire/devid/pi.pub": "old", "spire/devid/pi.priv": "old",
		}, args: []string{"pi"}, exists: "spire/devid/pi.pem"},
		{name: "x509pop certificate", spec: oneService, files: map[string]string{
			"x509pop.cue": x509pop, "spire/devid/pi.pem": "old",
		}, args: []string{"pi"}, exists: "spire/devid/pi.pem"},
		{name: "public area", spec: oneService, files: map[string]string{"spire/devid/pi.pub": "old"}, args: []string{"pi"}, exists: "spire/devid/pi.pub"},
		{name: "private part", spec: oneService, files: map[string]string{"spire/devid/pi.priv": "old"}, args: []string{"pi"}, exists: "spire/devid/pi.priv"},

		{name: "next certificate", spec: oneService, files: map[string]string{"spire/devid/pi.next.pem": "old"}, args: []string{"--next", "pi"}, exists: "spire/devid/pi.next.pem"},
		{name: "next public area", spec: oneService, files: map[string]string{"spire/devid/pi.next.pub": "old"}, args: []string{"--next", "pi"}, exists: "spire/devid/pi.next.pub"},
		{name: "next private part", spec: oneService, files: map[string]string{"spire/devid/pi.next.priv": "old"}, args: []string{"--next", "pi"}, exists: "spire/devid/pi.next.priv"},

		{name: "dir", spec: oneService, files: map[string]string{"other/pi.pem": "old"}, args: []string{"--dir", "other", "pi"}, exists: "other/pi.pem"},
		{name: "dir and next", spec: oneService, files: map[string]string{"other/pi.next.priv": "old"}, args: []string{"--dir", "other", "--next", "pi"}, exists: "other/pi.next.priv"},

		// This spec sets devidDir, and has these files there.
		{name: "devidDir", spec: devids, args: []string{"a"}, exists: "certs/a.pem"},
		{name: "devidDir and next", spec: devids, args: []string{"--next", "a"}, exists: "certs/a.next.pem"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(tt.spec)); err != nil {
				t.Fatal(err)
			}
			for name, data := range tt.files {
				p := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want := []string{tt.want}
			if tt.exists != "" {
				want = []string{filepath.Join(dir, tt.exists) + " exists", "use --replace"}
			}

			cmd := hostDevIDCmd(&config{Spec: dir, Cache: t.TempDir()})
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.ExecuteContext(t.Context())
			for _, w := range want {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("error = %v, want it to contain %q", err, w)
				}
			}
		})
	}
}
