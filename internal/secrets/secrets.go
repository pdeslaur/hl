// Package secrets resolves 1Password secrets and derives per-host values
// from them.
package secrets

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/1password/onepassword-sdk-go"
)

// Base is the 1Password item that secret references are relative to.
const Base = "op://Personal/HomeInfra/"

// Resolver resolves secret references, relative to Base, to their values.
type Resolver interface {
	ResolveAll(ctx context.Context, refs []string) (map[string]string, error)
}

// Derive returns hex(HMAC-SHA256(key, name)): a per-host or per-service
// password derived from a shared key, as dns01proxy expects.
func Derive(key, name string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(name))
	return hex.EncodeToString(m.Sum(nil))
}

// OnePassword resolves secrets through the 1Password desktop app.
type OnePassword struct {
	// Account is the account name shown in the app's sidebar.
	Account string
}

// ResolveAll resolves every reference with a single call.
func (o OnePassword) ResolveAll(ctx context.Context, refs []string) (map[string]string, error) {
	if len(refs) == 0 {
		return map[string]string{}, nil
	}
	if o.Account == "" {
		return nil, fmt.Errorf("OP_ACCOUNT is required to resolve secrets (account name from the 1Password sidebar)")
	}
	client, err := onepassword.NewClient(ctx,
		onepassword.WithDesktopAppIntegration(o.Account),
		onepassword.WithIntegrationInfo("hl", "v1.0.0"),
	)
	if err != nil {
		return nil, fmt.Errorf("connecting to 1Password: %w", err)
	}

	full := make([]string, len(refs))
	for i, r := range refs {
		full[i] = Base + r
	}
	resp, err := client.Secrets().ResolveAll(ctx, full)
	if err != nil {
		return nil, fmt.Errorf("resolving secrets: %w", err)
	}

	out := make(map[string]string, len(refs))
	var failed []string
	for _, r := range refs {
		res, ok := resp.IndividualResponses[Base+r]
		switch {
		case !ok:
			failed = append(failed, r+": no response")
		case res.Error != nil:
			failed = append(failed, fmt.Sprintf("%s: %s", r, res.Error.Type))
		case res.Content == nil:
			failed = append(failed, r+": empty response")
		default:
			out[r] = res.Content.Secret
		}
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return nil, fmt.Errorf("resolving secrets: %v", failed)
	}
	return out, nil
}
