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

	"github.com/1password/onepassword-sdk-go"
)

// Resolver is one provider: it resolves its references, like
// op://vault/item/field for 1Password, to their values.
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
	return secretValues(refs, resp)
}

// secretValues returns the value of every reference in 1Password's response,
// or no values and one error that lists each reference that failed, and why.
func secretValues(refs []string, resp onepassword.ResolveAllResponse) (map[string]string, error) {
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

// Ref names a secret: the provider that holds it, and that provider's
// reference to it.
type Ref struct {
	Provider string
	Ref      string
}

// Providers resolves each secret with the provider that holds it, by name:
// op for 1Password, env for hl's environment. Each provider gets its
// references in one call.
type Providers map[string]Resolver

// ResolveAll resolves every secret, batched by provider. An empty value is an
// error: HMAC and Bcrypt would derive from it a password anyone can compute.
func (p Providers) ResolveAll(ctx context.Context, refs []Ref) (map[Ref]string, error) {
	byProvider := map[string][]string{}
	for _, r := range refs {
		if _, ok := p[r.Provider]; !ok {
			return nil, fmt.Errorf("secret %q: no provider %q (known: %v)", r.Ref, r.Provider, slices.Sorted(maps.Keys(p)))
		}
		byProvider[r.Provider] = append(byProvider[r.Provider], r.Ref)
	}
	out := make(map[Ref]string, len(refs))
	var empty []string
	for _, name := range slices.Sorted(maps.Keys(byProvider)) {
		vals, err := p[name].ResolveAll(ctx, byProvider[name])
		if err != nil {
			return nil, err
		}
		for ref, v := range vals {
			if v == "" {
				empty = append(empty, name+" "+ref)
			}
			out[Ref{Provider: name, Ref: ref}] = v
		}
	}
	if len(empty) > 0 {
		sort.Strings(empty)
		return nil, fmt.Errorf("resolving secrets: %v are empty", empty)
	}
	return out, nil
}

// Env resolves the names of hl's environment variables to their values. Each
// must be set.
type Env struct {
	// Lookup is os.LookupEnv, unless a test replaces it.
	Lookup func(string) (string, bool)
}

// ResolveAll resolves every variable.
func (e Env) ResolveAll(_ context.Context, names []string) (map[string]string, error) {
	lookup := e.Lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	out := make(map[string]string, len(names))
	var unset []string
	for _, name := range names {
		v, ok := lookup(name)
		if !ok {
			unset = append(unset, name)
			continue
		}
		out[name] = v
	}
	if len(unset) > 0 {
		return nil, fmt.Errorf("resolving secrets: environment variables %v are unset", unset)
	}
	return out, nil
}
