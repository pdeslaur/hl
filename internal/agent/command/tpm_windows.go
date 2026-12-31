package command

import (
	"errors"
	"io"
)

// hl-agent runs on Linux hosts alone. This lets it build for Windows too, as
// gopls does once the module has Windows-only files.
func openTPM(string) (io.ReadWriteCloser, error) { return nil, errors.ErrUnsupported }
