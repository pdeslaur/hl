package spec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// wireguardDir holds the public keys of forwarders and forwarded services,
// under the spec: <name>.pub.
const wireguardDir = "wireguard"

// wireguardSource returns a CUE file of package pkg supplying, as defaults
// of the lab's wireguard.keys, the public keys in dir's <name>.pub files: a
// lab setting a key of its own keeps it, and a lab without wireguard is
// left alone.
func wireguardSource(pkg, dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".pub"); ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	slices.Sort(names)

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nwireguard?: keys: {\n", pkg)
	for _, n := range names {
		key, err := os.ReadFile(filepath.Join(dir, n+".pub"))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\t%s: *%s | _\n", strconv.Quote(n), strconv.Quote(strings.TrimSpace(string(key))))
	}
	b.WriteString("}\n")
	return b.String(), nil
}
