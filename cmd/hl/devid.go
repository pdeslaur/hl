package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/home-infra/hl/internal/deploy"
	"github.com/pdeslaur/home-infra/hl/internal/devid"
	"github.com/pdeslaur/home-infra/hl/internal/spec"
)

func hostDevIDCmd(cfg *config) *cobra.Command {
	var dir string
	var replace bool
	cmd := &cobra.Command{
		Use:   "devid <host>",
		Short: "Make a DevID in the host's TPM, for SPIRE's tpm_devid attestor",
		Long: `Make a DevID in the host's TPM, for SPIRE's tpm_devid attestor: a key
made in the TPM and a certificate it signs for itself, with the host's name as
its common name. Writes, under the spec:

  <dir>/<host>.pem   the certificate, which the server lists as trusted
  <dir>/<host>.pub   the key's public area
  <dir>/<host>.priv  the key's private part, encrypted to the TPM

The key never leaves the TPM, so the files are useless with any other TPM.
The agent's SPIFFE ID ends with the certificate's SHA-1 fingerprint, which
this prints: a new DevID is a new agent ID, so an existing one is replaced
only with --replace.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			host := args[0]
			s, err := spec.Load(ctx, cfg.Spec)
			if err != nil {
				return err
			}
			if _, ok := s.Hosts[host]; !ok {
				return fmt.Errorf("no host %q (hosts: %v)", host, s.HostNames())
			}

			base := filepath.Join(cfg.Spec, dir, host)
			paths := []string{base + ".pem", base + ".pub", base + ".priv"}
			if !replace {
				for _, p := range paths {
					if _, err := os.Stat(p); err == nil {
						return fmt.Errorf("%s exists: a new DevID changes %s's agent ID, use --replace", p, host)
					}
				}
			}

			var c *devid.Credential
			err = withSession(ctx, cfg, deployer(cfg), s, host, func(sess *deploy.Session) error {
				c, err = sess.DevID(ctx, devid.Request{CommonName: host})
				return err
			})
			if err != nil {
				return err
			}
			fp, err := devid.Fingerprint(c.Certificate)
			if err != nil {
				return err
			}

			if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
				return err
			}
			for i, data := range [][]byte{c.Certificate, c.Public, c.Private} {
				if err := os.WriteFile(paths[i], data, 0o644); err != nil {
					return err
				}
			}
			fmt.Printf("%s: wrote %s.{pem,pub,priv}\nfingerprint %s\n", host, base, fp)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "spire/devid", "directory under the spec to write the DevID to")
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the host's DevID, and so its agent ID")
	return cmd
}
