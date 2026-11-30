package spec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modfile"
	"cuelang.org/go/mod/module"
)

// modulePath is the path of hl's CUE module, which specs list in their
// module file's deps.
const modulePath = "github.com/pdeslaur/hl@v0"

// registry serves hl's CUE module from the files embedded in hl, whatever
// version a spec's module file asks for, and every other module from the
// registry CUE would use without it. CUE's loader reads a module's files from
// disk, so the embedded files are extracted into the cache the first time a
// spec imports them, in a directory named after their hash.
type registry struct {
	files fs.FS
	mod   *modfile.File
	cache string
	next  modconfig.Registry

	extract func() (string, error)
}

func newRegistry(files fs.FS, cache string) (*registry, error) {
	data, err := fs.ReadFile(files, "cue.mod/module.cue")
	if err != nil {
		return nil, fmt.Errorf("reading hl's CUE module file: %w", err)
	}
	mod, err := modfile.Parse(data, "cue.mod/module.cue")
	if err != nil {
		return nil, fmt.Errorf("parsing hl's CUE module file: %w", err)
	}
	if mod.QualifiedModule() != modulePath {
		return nil, fmt.Errorf("hl's CUE module is %s, want %s", mod.QualifiedModule(), modulePath)
	}
	r := &registry{
		files: files,
		mod:   mod,
		cache: cache,
		next: &modconfig.LazyRegistry{New: func() (modconfig.CachedRegistry, error) {
			return modconfig.NewRegistry(nil)
		}},
	}
	r.extract = sync.OnceValues(r.extractFiles)
	return r, nil
}

func (r *registry) ModFile(ctx context.Context, mv module.Version) (*modfile.File, error) {
	if mv.Path() == modulePath {
		return r.mod, nil
	}
	return r.next.ModFile(ctx, mv)
}

func (r *registry) Fetch(ctx context.Context, mv module.Version) (module.SourceLoc, error) {
	if mv.Path() != modulePath {
		return r.next.Fetch(ctx, mv)
	}
	dir, err := r.extract()
	if err != nil {
		return module.SourceLoc{}, err
	}
	return module.SourceLoc{FS: module.OSDirFS(dir), Dir: "."}, nil
}

func (r *registry) ModuleVersions(ctx context.Context, mpath string) ([]string, error) {
	if mpath == modulePath {
		return []string{"v0.0.0"}, nil
	}
	return r.next.ModuleVersions(ctx, mpath)
}

// extractFiles writes the embedded files to <cache>/cue/<module>/<hash>,
// unless an earlier run did, and returns that directory.
func (r *registry) extractFiles() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(r.files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(r.files, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		h.Write(data)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hashing hl's CUE module: %w", err)
	}
	parent := filepath.Join(r.cache, "cue", filepath.FromSlash(modulePath))
	dir := filepath.Join(parent, hex.EncodeToString(h.Sum(nil)))
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}

	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("extracting hl's CUE module: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return "", fmt.Errorf("extracting hl's CUE module: %w", err)
	}
	defer os.RemoveAll(tmp)
	if err := os.CopyFS(tmp, r.files); err != nil {
		return "", fmt.Errorf("extracting hl's CUE module: %w", err)
	}
	// Another hl may have extracted the same files meanwhile.
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(dir); statErr == nil {
			return dir, nil
		}
		return "", fmt.Errorf("extracting hl's CUE module: %w", err)
	}
	return dir, nil
}

// implicitModulePath is the module of a spec with no module file of its own.
const implicitModulePath = "spec.hl.internal@v0"

// config returns the configuration that loads the CUE package in dir. A spec
// with no module file of its own, in dir or above it, gets one that imports
// only hl's module, at the CUE language version hl's module uses.
func (r *registry) config(dir string) (*load.Config, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	cfg := &load.Config{Dir: abs, Registry: r}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "cue.mod", "module.cue")); err == nil {
			return cfg, nil
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	src := fmt.Sprintf("module: %q\nlanguage: version: %q\ndeps: %q: v: \"v0.0.0\"\n",
		implicitModulePath, r.mod.Language.Version, modulePath)
	cfg.ModuleRoot = abs
	cfg.Overlay = map[string]load.Source{
		filepath.Join(abs, "cue.mod", "module.cue"): load.FromString(src),
	}
	return cfg, nil
}
