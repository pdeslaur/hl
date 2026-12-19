package hlet

import "errors"

// hlet runs on Linux hosts alone. This lets the package build for Windows
// too, as gopls does once the module has Windows-only files, and the
// dashboard, which imports it.
func diskSpace(string) (total, free uint64, err error) { return 0, 0, errors.ErrUnsupported }
