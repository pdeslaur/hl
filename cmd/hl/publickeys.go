package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
)

// savePublicKeys writes the public keys hosts reported once applied, such as
// WireGuard's, to their files under the spec in dir, where new or changed,
// and says which: the spec reads them, so the other end of a tunnel gets the
// key on its next apply. A key replacing another names the hosts of s whose
// modules hold the one it replaced, which need applying for it.
func savePublicKeys(dir string, s *spec.Spec, out io.Writer, reps []*wire.Report) error {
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
			cur, err := os.ReadFile(path)
			if err == nil && string(cur) == data {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(out, "wrote %s, the public key %s reported\n", rel, r.Scope)
			for _, h := range hostsHolding(s, strings.TrimSpace(string(cur))) {
				fmt.Fprintf(out, "%s holds the key it replaced: hl host apply %s\n", h, h)
			}
		}
	}
	return nil
}

// hostsHolding returns the hosts of s whose modules' options hold key, such
// as a forwarder's WireGuard peers, sorted.
func hostsHolding(s *spec.Spec, key string) []string {
	if s == nil || key == "" {
		return nil
	}
	var hosts []string
	for _, h := range s.HostNames() {
		for _, raw := range s.Hosts[h].Modules {
			if strings.Contains(string(raw), key) {
				hosts = append(hosts, h)
				break
			}
		}
	}
	return hosts
}
