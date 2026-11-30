package agent

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/crypto/curve25519"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

// reportPublicKeys adds to each report the public halves of its bundle's
// keys the host has generated, which units generate when they first start.
// A key not there yet is left out.
func (a *Agent) reportPublicKeys(bundles []*wire.Resolved, reports []*wire.Report) error {
	var errs []error
	for i, res := range bundles {
		for _, k := range res.PublicKeys {
			pub, err := a.publicKey(k)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", k.Path, err))
				continue
			}
			if reports[i].PublicKeys == nil {
				reports[i].PublicKeys = map[string]string{}
			}
			reports[i].PublicKeys[k.Name] = pub
		}
	}
	return errors.Join(errs...)
}

// publicKey returns the public half of the private key k.
func (a *Agent) publicKey(k bundle.PublicKey) (string, error) {
	data, err := os.ReadFile(a.path(k.Path))
	if err != nil {
		return "", err
	}
	switch k.Kind {
	case bundle.WireGuard:
		priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if err != nil || len(priv) != curve25519.ScalarSize {
			return "", fmt.Errorf("not a WireGuard private key")
		}
		pub, err := curve25519.X25519(priv, curve25519.Basepoint)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(pub), nil
	default:
		return "", fmt.Errorf("unknown key kind %q", k.Kind)
	}
}
