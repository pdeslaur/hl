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

// defaultDevIDDir is schema.#SPIRE.devidDir's default.
const defaultDevIDDir = "spire/devid"

// devidSource returns a CUE file of package pkg supplying, as defaults, each
// host's DevID and the certificate of the one replacing it, from the files
// `hl host devid` writes under dir: <host>.pem, .pub and .priv, and
// <host>.next.pem. A <host>.pem without .pub and .priv is an x509pop
// certificate, whose key is on the host. A host setting its own
// identity.devid, identity.x509pop or identity.next keeps it; a file of a host the spec doesn't have is ignored. Being part of
// the package from the start, rather than filled in once it's evaluated,
// they reach every comprehension reading hosts.
func devidSource(pkg, dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var hosts []string
	for _, e := range entries {
		if h, ok := strings.CutSuffix(e.Name(), ".pem"); ok && !strings.Contains(h, ".") {
			hosts = append(hosts, h)
		}
		if h, ok := strings.CutSuffix(e.Name(), ".next.pem"); ok && !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return "", nil
	}
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n_hlDevIDs: close({\n", pkg)
	for _, h := range hosts {
		file := filepath.Join(dir, h)
		fmt.Fprintf(&b, "\t%s: {\n", strconv.Quote(h))
		cert, err := os.ReadFile(file + ".pem")
		switch {
		case err == nil:
			pub, pubErr := os.ReadFile(file + ".pub")
			priv, privErr := os.ReadFile(file + ".priv")
			switch {
			case pubErr == nil && privErr == nil:
				fmt.Fprintf(&b, "\t\tdevid: {certificate: %s, public: %s, private: %s}\n", strconv.Quote(string(cert)), cueBytes(pub), cueBytes(priv))
			case errors.Is(pubErr, fs.ErrNotExist) && errors.Is(privErr, fs.ErrNotExist):
				// A certificate whose key is on the host, for x509pop.
				fmt.Fprintf(&b, "\t\tx509pop: certificate: %s\n", strconv.Quote(string(cert)))
			default:
				return "", fmt.Errorf("%s.pem without its whole key: %w", file, errors.Join(pubErr, privErr))
			}
		case !errors.Is(err, fs.ErrNotExist):
			return "", err
		}
		next, err := os.ReadFile(file + ".next.pem")
		switch {
		case err == nil:
			fmt.Fprintf(&b, "\t\tnext: certificate: %s\n", strconv.Quote(string(next)))
		case !errors.Is(err, fs.ErrNotExist):
			return "", err
		}
		b.WriteString("\t}\n")
	}
	b.WriteString(`})

hosts: [Name=string]: {
	if _hlDevIDs[Name] != _|_ {
		if _hlDevIDs[Name].devid != _|_ {identity: devid: *_hlDevIDs[Name].devid | _}
		if _hlDevIDs[Name].x509pop != _|_ {identity: x509pop: *_hlDevIDs[Name].x509pop | _}
		if _hlDevIDs[Name].next != _|_ {identity: next: *_hlDevIDs[Name].next | _}
	}
}
`)
	return b.String(), nil
}

// cueBytes returns a CUE bytes literal holding data.
func cueBytes(data []byte) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, c := range data {
		fmt.Fprintf(&b, "\\x%02x", c)
	}
	b.WriteByte('\'')
	return b.String()
}
