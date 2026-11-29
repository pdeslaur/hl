// Package secrets resolves secrets from their providers, 1Password and the
// environment, and derives per-host values from them.
package secrets

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/1password/onepassword-sdk-go"
)

// Resolver resolves secret references, like op://vault/item/field or
// env://NAME, to their values.
type Resolver interface {
	ResolveAll(ctx context.Context, refs []string) (map[string]string, error)
}

// HMAC returns hex(HMAC-SHA256(key, name)): a per-host or per-service
// password derived from a shared key, as dns01proxy expects.
func HMAC(key, name string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(name))
	return hex.EncodeToString(m.Sum(nil))
}

// OnePassword resolves secrets through the 1Password desktop app.
type OnePassword struct {
	// Account is the account name shown in the app's sidebar, or its UUID.
	Account string
}

// ResolveAll resolves every reference with a single call.
func (o OnePassword) ResolveAll(ctx context.Context, refs []string) (map[string]string, error) {
	if len(refs) == 0 {
		return map[string]string{}, nil
	}
	if o.Account == "" {
		return nil, fmt.Errorf("OP_ACCOUNT is required to resolve secrets (the 1Password account's UUID, or its name in the app's sidebar)")
	}
	client, err := onepassword.NewClient(ctx,
		onepassword.WithDesktopAppIntegration(o.Account),
		onepassword.WithIntegrationInfo("hl", "v1.0.0"),
	)
	if err != nil {
		return nil, fmt.Errorf("connecting to 1Password: %w", err)
	}

	resp, err := client.Secrets().ResolveAll(ctx, refs)
	if err != nil {
		return nil, fmt.Errorf("resolving secrets: %w", err)
	}

	out := make(map[string]string, len(refs))
	var failed []string
	for _, r := range refs {
		res, ok := resp.IndividualResponses[r]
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

// Providers resolves each reference with the provider its scheme names, the
// part before "://": op for 1Password, env for an environment variable.
// Each provider gets its references in one call.
type Providers map[string]Resolver

// ResolveAll resolves every reference, batched by provider.
func (p Providers) ResolveAll(ctx context.Context, refs []string) (map[string]string, error) {
	byScheme := map[string][]string{}
	for _, r := range refs {
		scheme, _, ok := strings.Cut(r, "://")
		if !ok {
			return nil, fmt.Errorf("secret %q names no provider", r)
		}
		if _, ok := p[scheme]; !ok {
			return nil, fmt.Errorf("secret %q: no provider %q (known: %v)", r, scheme, slices.Sorted(maps.Keys(p)))
		}
		byScheme[scheme] = append(byScheme[scheme], r)
	}
	out := make(map[string]string, len(refs))
	for _, scheme := range slices.Sorted(maps.Keys(byScheme)) {
		vals, err := p[scheme].ResolveAll(ctx, byScheme[scheme])
		if err != nil {
			return nil, err
		}
		maps.Copy(out, vals)
	}
	return out, nil
}

// Env resolves env://<name> to the value of hl's environment variable name,
// which must be set.
type Env struct {
	// Lookup is os.LookupEnv, unless a test replaces it.
	Lookup func(string) (string, bool)
}

// ResolveAll resolves every reference.
func (e Env) ResolveAll(_ context.Context, refs []string) (map[string]string, error) {
	lookup := e.Lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	out := make(map[string]string, len(refs))
	var unset []string
	for _, r := range refs {
		name, ok := strings.CutPrefix(r, "env://")
		if !ok {
			return nil, fmt.Errorf("secret %q isn't an environment variable", r)
		}
		v, ok := lookup(name)
		if !ok {
			unset = append(unset, name)
			continue
		}
		out[r] = v
	}
	if len(unset) > 0 {
		return nil, fmt.Errorf("resolving secrets: environment variables %v are unset", unset)
	}
	return out, nil
}
