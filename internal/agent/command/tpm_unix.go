//go:build !windows

package command

import (
	"io"

	"github.com/google/go-tpm/legacy/tpm2"
)

// openTPM opens the TPM at the device path.
func openTPM(path string) (io.ReadWriteCloser, error) { return tpm2.OpenTPM(path) }
