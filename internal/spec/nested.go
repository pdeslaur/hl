package spec

import (
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	cuebuild "cuelang.org/go/cue/build"
	"cuelang.org/go/cue/load"
)

// addNested adds to inst, the package at the top of cfg.Dir, the CUE files in
// its subdirectories, which must be of the same package. CUE itself only joins
// a directory's files with its ancestors', so each subdirectory is loaded on
// its own, which resolves its imports and its files' embeds, and its own files
// and imports are moved to inst. Like CUE's loader, it skips cue.mod and names
// starting with "." or "_".
func addNested(inst *cuebuild.Instance, cfg *load.Config) error {
	dirs := map[string]bool{}
	err := filepath.WalkDir(cfg.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		skipped := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		if d.IsDir() {
			if path != cfg.Dir && (skipped || name == "cue.mod") {
				return filepath.SkipDir
			}
			return nil
		}
		if dir := filepath.Dir(path); dir != cfg.Dir && filepath.Ext(name) == ".cue" && !skipped {
			dirs[dir] = true
		}
		return nil
	})
	if err != nil || len(dirs) == 0 {
		return err
	}

	var args []string
	for _, d := range slices.Sorted(maps.Keys(dirs)) {
		rel, err := filepath.Rel(cfg.Dir, d)
		if err != nil {
			return err
		}
		args = append(args, "./"+filepath.ToSlash(rel))
	}
	for _, sub := range load.Instances(args, cfg) {
		if sub.Err != nil {
			return sub.Err
		}
		if sub.PkgName != inst.PkgName {
			return fmt.Errorf("%s: package %q, want %q", sub.Dir, sub.PkgName, inst.PkgName)
		}
		// CUE finds an import by its path with a major version, which a load
		// only adds for the packages it resolved. This one resolved those of
		// every subdirectory and, through their ancestors' files, inst's.
		inst.CanonicalImportPath = sub.CanonicalImportPath
		// Its ancestors' files are in it too.
		for _, f := range sub.Files {
			if filepath.Dir(f.Filename) != sub.Dir {
				continue
			}
			if err := inst.AddSyntax(f); err != nil {
				return err
			}
		}
		for _, imp := range sub.Imports {
			if inst.LookupImport(imp.ImportPath) == nil {
				inst.Imports = append(inst.Imports, imp)
			}
		}
	}
	return nil
}
