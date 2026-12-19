package agent

import (
	"errors"
	"io/fs"
	"os"
)

// hl-agent runs on Linux hosts alone. These let the package build for
// Windows too, as gopls does once the module has Windows-only files.

func lockFile(*os.File) error { return errors.ErrUnsupported }

func fileOwner(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
