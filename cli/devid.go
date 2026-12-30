package cli

import (
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/spec"
)

func hostDevIDCmd(cfg *config) *cobra.Command {
	var dir string
	var replace, next bool
	cmd := &cobra.Command{
		Use:   "devid <host>",
		Short: "Make the key and certificate the host's SPIRE agent attests with",
		Long: `Make a DevID in the host's TPM, for SPIRE's tpm_devid attestor: a key
made in the TPM and a certificate it signs for itself, with the host's name as
its common name. Writes, under the spec's identity.devidDir (spire/devid by
default), which hl reads as the host's identity.devid:

  <host>.pem   the certificate, which the server lists as trusted
  <host>.pub   the key's public area
  <host>.priv  the key's private part, encrypted to the TPM

The key never leaves the TPM, so the files are useless with any other TPM.
The agent's SPIFFE ID ends with the certificate's SHA-1 fingerprint, which
this prints: a new DevID is a new agent ID, so an existing one is replaced
only with --replace.

To replace a DevID without the agent losing its entries, make the new one
with --next, as <host>.next.*: the server accepts both agent IDs once
applied. Then rename <host>.next.* to <host>.* and apply the host, whose
agent attests with the new one.

A host whose identity.attest is x509pop has no TPM: the host makes an ECDSA
key on its disk instead, in /etc/spire-agent/x509pop/<fingerprint>.key,
readable by root alone and never leaving it, and signs the certificate with
it. Only <host>.pem is written, which the server trusts as its own CA.

What the host returns is checked before anything is written: a certificate
that could sign others, names another host or comes with anything else is
refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			host := args[0]
			s, err := spec.Load(ctx, cfg.Spec, cfg.Cache)
			if err != nil {
				return err
			}
			if _, ok := s.Hosts[host]; !ok {
				return fmt.Errorf("no host %q (hosts: %v)", host, s.HostNames())
			}
			if dir == "" {
				dir = s.DevIDDir()
			}

			name := host
			if next {
				name += ".next"
			}
			base := filepath.Join(cfg.Spec, dir, name)
			if !replace {
				for _, p := range devIDPaths(base) {
					if _, err := os.Stat(p); err == nil {
						return fmt.Errorf("%s exists: a new DevID changes %s's agent ID, use --replace", p, host)
					}
				}
			}

			// A host attesting with x509pop makes a key on its disk instead.
			x509pop := s.Hosts[host].Attest() == "x509pop"
			req := devid.Request{CommonName: host, X509Pop: x509pop}
			var c *devid.Credential
			err = withSession(ctx, cfg, deployer(cfg), s, host, func(sess *deploy.Session) error {
				c, err = sess.DevID(ctx, req)
				return err
			})
			if err != nil {
				return err
			}
			fp, err := saveDevID(base, req, c)
			if err != nil {
				return fmt.Errorf("%s: %w", host, err)
			}
			if x509pop {
				fmt.Printf("%s: wrote %s.pem, its key in %s on the host\nfingerprint %s\n", host, base, devid.X509PopKey(fp), fp)
				return nil
			}
			fmt.Printf("%s: wrote %s.{pem,pub,priv}\nfingerprint %s\n", host, base, fp)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory under the spec to write the DevID to (default: the spec's identity.devidDir)")
	cmd.Flags().BoolVar(&next, "next", false, "make the DevID replacing the host's, as <host>.next.*")
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the host's DevID, and so its agent ID")
	return cmd
}

// devIDPaths returns the files of the DevID at base: its certificate, then
// its key's public area and private part.
func devIDPaths(base string) []string {
	return []string{base + ".pem", base + ".pub", base + ".priv"}
}

// saveDevID writes c, which the host returned for r, to base's files, and
// returns its fingerprint. It touches no file unless c is valid.
func saveDevID(base string, r devid.Request, c *devid.Credential) (string, error) {
	cert, err := devid.Validate(r, c)
	if err != nil {
		return "", fmt.Errorf("refused the host's DevID: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	fp, err := devid.Fingerprint(certPEM)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		return "", err
	}
	paths := devIDPaths(base)
	files := [][]byte{certPEM, c.Public, c.Private}
	if r.X509Pop {
		// The certificate alone: hl reads a .pem without .pub and .priv as
		// x509pop's.
		files = files[:1]
		for _, p := range paths[1:] {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return "", err
			}
		}
	}
	for i, data := range files {
		if err := os.WriteFile(paths[i], data, 0o644); err != nil {
			return "", err
		}
	}
	return fp, nil
}
