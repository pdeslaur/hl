// Package hl holds hl's CUE module, embedded in the binary so that a spec
// imports its packages without a registry, at the version hl was built with.
// Third-party Go modules can register their own embedded CUE modules via
// RegisterCUE so custom hl binaries serve them the same way.
package hl

import (
	"embed"
	"io/fs"
	"sync"
)

// CUE is the CUE module github.com/pdeslaur/hl@v0: its module file and the
// packages a spec imports.
//
//go:embed cue.mod/module.cue *.cue schema/*.cue modules/*/*.cue modules/*/*/*.cue bastions/*/*.cue
var CUE embed.FS

var (
	cueMu    sync.RWMutex
	extraCUE []fs.FS
)

// RegisterCUE registers an additional embedded CUE module (containing its own
// cue.mod/module.cue and package files) so hl's spec loader serves it from
// memory without requiring a CUE registry. Call from a third-party module's
// init().
func RegisterCUE(files fs.FS) {
	if files == nil {
		panic("hl.RegisterCUE: nil fs.FS")
	}
	cueMu.Lock()
	defer cueMu.Unlock()
	extraCUE = append(extraCUE, files)
}

// CUEModules returns hl's built-in CUE module followed by any modules
// registered via RegisterCUE.
func CUEModules() []fs.FS {
	cueMu.RLock()
	defer cueMu.RUnlock()
	out := make([]fs.FS, 0, 1+len(extraCUE))
	out = append(out, CUE)
	out = append(out, extraCUE...)
	return out
}
