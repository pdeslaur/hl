// Package artifact downloads files hl ships to hosts, checks them and keeps
// them in a local cache.
package artifact

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
)

// Fetch returns the local path of the artifact's file, downloading it into
// cacheDir/artifacts/<sha256>/ the first time. The download must match the
// artifact's checksum.
func Fetch(ctx context.Context, client *http.Client, cacheDir string, a bundle.Artifact) (string, error) {
	name := a.Extract
	if name == "" {
		name = path.Base(a.URL)
	}
	dir := filepath.Join(cacheDir, "artifacts", a.SHA256)
	dest := filepath.Join(dir, filepath.Base(name))
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}

	clog.FromContext(ctx).Info("downloading", "url", a.URL)
	archive, err := download(ctx, client, a)
	if err != nil {
		return "", err
	}
	defer os.Remove(archive)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := dest + ".tmp"
	if a.Extract == "" {
		err = os.Rename(archive, tmp)
	} else {
		err = extract(archive, a.Extract, tmp)
	}
	if err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("%s: %w", a.URL, err)
	}
	return dest, os.Rename(tmp, dest)
}

// download saves the URL to a temp file and checks its sha256.
func download(ctx context.Context, client *http.Client, a bundle.Artifact) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", a.URL, resp.Status)
	}

	f, err := os.CreateTemp("", "hl-artifact-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != a.SHA256 {
			err = fmt.Errorf("%s: checksum %s, want %s", a.URL, got, a.SHA256)
		}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// extract copies the file named name out of a .tar.gz.
func extract(archive, name, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("no %s in the archive", name)
		}
		if err != nil {
			return err
		}
		if path.Clean(hdr.Name) != name || hdr.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	}
}
