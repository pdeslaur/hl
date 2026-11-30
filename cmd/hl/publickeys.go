package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/internal/wire"
)

// savePublicKeys writes the public keys hosts reported once applied, such as
// WireGuard's, to their files under the spec in dir, where new or changed,
// and says which: the spec reads them, so the other end of a tunnel gets the
// key on its next apply.
func savePublicKeys(dir string, out io.Writer, reps []*wire.Report) error {
	for _, r := range reps {
		if r == nil {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(r.PublicKeys)) {
			rel := filepath.Clean(name)
			if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
				return fmt.Errorf("public key %q is outside the spec", name)
			}
			path := filepath.Join(dir, rel)
			data := r.PublicKeys[name] + "\n"
			if cur, err := os.ReadFile(path); err == nil && string(cur) == data {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(out, "wrote %s, the public key %s reported\n", rel, r.Scope)
		}
	}
	return nil
}
