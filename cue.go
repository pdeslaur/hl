// Package hl holds hl's CUE module, embedded in the binary so that a spec
// imports its packages without a registry, at the version hl was built with.
package hl

import "embed"

// CUE is the CUE module github.com/pdeslaur/hl@v0: its module file and the
// packages a spec imports.
//
//go:embed cue.mod/module.cue *.cue schema/*.cue modules/*/*.cue modules/*/*/*.cue bastions/*/*.cue
var CUE embed.FS
