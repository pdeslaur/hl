package spec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modfile"
	"cuelang.org/go/mod/module"
)

// modulePath is the path of hl's CUE module, which specs list in their
// module file's deps.
const modulePath = "github.com/pdeslaur/hl@v0"

type embeddedModule struct {
	path    string
	files   fs.FS
	mod     *modfile.File
	cache   string
	extract func() (string, error)
}

// registry serves hl's CUE module—and any third-party CUE modules registered
// via hl.RegisterCUE—from the files embedded in the binary, whatever version a
// spec's module file asks for, and every other module from the registry CUE
// would use without it. CUE's loader reads a module's files from disk, so each
// embedded module is extracted into the cache the first time a spec imports
// it, in a directory named after its hash.
type registry struct {
	modules map[string]*embeddedModule
	hlMod   *modfile.File
	next    modconfig.Registry
}

func newRegistry(filesList []fs.FS, cache string) (*registry, error) {
	r := &registry{
		modules: make(map[string]*embeddedModule, len(filesList)),
		next: &modconfig.LazyRegistry{New: func() (modconfig.CachedRegistry, error) {
			return modconfig.NewRegistry(nil)
		}},
	}
	for _, files := range filesList {
		data, err := fs.ReadFile(files, "cue.mod/module.cue")
		if err != nil {
			return nil, fmt.Errorf("reading embedded CUE module file: %w", err)
		}
		mod, err := modfile.Parse(data, "cue.mod/module.cue")
		if err != nil {
			return nil, fmt.Errorf("parsing embedded CUE module file: %w", err)
		}
		mpath := mod.QualifiedModule()
		if _, dup := r.modules[mpath]; dup {
			return nil, fmt.Errorf("embedded CUE module %s registered twice", mpath)
		}
		em := &embeddedModule{
			path:  mpath,
			files: files,
			mod:   mod,
			cache: cache,
		}
		em.extract = sync.OnceValues(em.extractFiles)
		r.modules[mpath] = em
	}
	hlMod, ok := r.modules[modulePath]
	if !ok {
		return nil, fmt.Errorf("hl's CUE module %s is missing", modulePath)
	}
	r.hlMod = hlMod.mod
	return r, nil
}

func (r *registry) ModFile(ctx context.Context, mv module.Version) (*modfile.File, error) {
	if em, ok := r.modules[mv.Path()]; ok {
		return em.mod, nil
	}
	return r.next.ModFile(ctx, mv)
}

func (r *registry) Fetch(ctx context.Context, mv module.Version) (module.SourceLoc, error) {
	em, ok := r.modules[mv.Path()]
	if !ok {
		return r.next.Fetch(ctx, mv)
	}
	dir, err := em.extract()
	if err != nil {
		return module.SourceLoc{}, err
	}
	return module.SourceLoc{FS: module.OSDirFS(dir), Dir: "."}, nil
}

func (r *registry) ModuleVersions(ctx context.Context, mpath string) ([]string, error) {
	if _, ok := r.modules[mpath]; ok {
		return []string{"v0.0.0"}, nil
	}
	return r.next.ModuleVersions(ctx, mpath)
}

// extractFiles writes the embedded files to <cache>/cue/<module>/<hash>,
// unless an earlier run did, and returns that directory.
func (em *embeddedModule) extractFiles() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(em.files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(em.files, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		h.Write(data)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hashing CUE module %s: %w", em.path, err)
	}
	parent := filepath.Join(em.cache, "cue", filepath.FromSlash(em.path))
	dir := filepath.Join(parent, hex.EncodeToString(h.Sum(nil)))
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}

	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("extracting CUE module %s: %w", em.path, err)
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return "", fmt.Errorf("extracting CUE module %s: %w", em.path, err)
	}
	defer os.RemoveAll(tmp)
	if err := os.CopyFS(tmp, em.files); err != nil {
		return "", fmt.Errorf("extracting CUE module %s: %w", em.path, err)
	}
	// Another hl may have extracted the same files meanwhile.
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(dir); statErr == nil {
			return dir, nil
		}
		return "", fmt.Errorf("extracting CUE module %s: %w", em.path, err)
	}
	return dir, nil
}

// implicitModulePath is the module of a spec with no module file of its own.
const implicitModulePath = "spec.hl.internal@v0"

// config returns the configuration that loads the CUE package in dir. A spec
// with no module file of its own, in dir or above it, gets one that imports
// hl's module and any embedded third-party modules registered via RegisterCUE,
// at the CUE language version hl's module uses.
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
	var b strings.Builder
	fmt.Fprintf(&b, "module: %q\nlanguage: version: %q\ndeps: {\n",
		implicitModulePath, r.hlMod.Language.Version)
	for _, mpath := range slices.Sorted(maps.Keys(r.modules)) {
		fmt.Fprintf(&b, "\t%q: v: \"v0.0.0\"\n", mpath)
	}
	b.WriteString("}\n")
	cfg.ModuleRoot = abs
	cfg.Overlay = map[string]load.Source{
		filepath.Join(abs, "cue.mod", "module.cue"): load.FromString(b.String()),
	}
	return cfg, nil
}
