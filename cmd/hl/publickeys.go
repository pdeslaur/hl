package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
)

// savePublicKeys writes the public keys hosts reported once applied, such as
// WireGuard's, to their files under the spec in dir, where new or changed,
// and says which: the spec reads them, so the other end of a tunnel gets the
// key on its next apply. Only keys declared by the corresponding materialized
// bundle are accepted, and each value is validated for its kind. A key
// replacing another names the hosts of s whose modules hold the one it
// replaced, which need applying for it.
func savePublicKeys(dir string, s *spec.Spec, out io.Writer, ms []*deploy.Materialized, reps []*wire.Report) error {
	if len(reps) > len(ms) {
		return fmt.Errorf("agent returned %d reports for %d bundles", len(reps), len(ms))
	}
	for i, r := range reps {
		if r == nil {
			continue
		}
		if len(r.PublicKeys) == 0 {
			continue
		}
		expected := make(map[string]bundle.PublicKey, len(ms[i].Resolved.PublicKeys))
		for _, k := range ms[i].Resolved.PublicKeys {
			expected[k.Name] = k
		}
		for _, name := range slices.Sorted(maps.Keys(r.PublicKeys)) {
			k, ok := expected[name]
			if !ok {
				return fmt.Errorf("host reported undeclared public key %q for %s", name, r.Scope)
			}
			rel := filepath.Clean(name)
			if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
				return fmt.Errorf("public key %q is outside the spec", name)
			}
			val := r.PublicKeys[name]
			if err := validatePublicKey(k.Kind, val); err != nil {
				return fmt.Errorf("public key %q: %w", name, err)
			}
			path := filepath.Join(dir, rel)
			data := val + "\n"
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

// validatePublicKey checks that val is a valid encoded public key of kind.
func validatePublicKey(kind bundle.KeyKind, val string) error {
	switch kind {
	case bundle.WireGuard:
		if strings.ContainsAny(val, " \t\r\n") {
			return fmt.Errorf("wireguard key contains whitespace")
		}
		raw, err := base64.StdEncoding.DecodeString(val)
		if err != nil || len(raw) != 32 || base64.StdEncoding.EncodeToString(raw) != val {
			return fmt.Errorf("invalid wireguard public key")
		}
		return nil
	default:
		return fmt.Errorf("unknown public key kind %q", kind)
	}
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
