package dashboard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// scopes are what the dashboard asks of the issuer: groups is for whoever
// checks the access token, and offline_access gives a refresh token.
const scopes = "openid profile groups offline_access"

// errRejected is returned, wrapped, when the issuer refuses the code or refresh
// token itself: invalid_grant once it's invalid, expired or revoked, and
// access_denied, PocketID's answer for a user no longer allowed the client.
var errRejected = errors.New("refused by the issuer")

// tokens is what the issuer's token endpoint answers.
type tokens struct {
	ID        string `json:"id_token"`
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int64  `json:"expires_in"`
}

// identity is who an ID token names.
type identity struct {
	subject, name string
	expires       time.Time
}

// discover returns the issuer's endpoints and keys, fetched on first use: the
// dashboard starts without the issuer, which may be a service of the same lab.
func (s *SignIn) discover(ctx context.Context) (*oidc.Provider, error) {
	s.mu.Lock()
	p := s.provider
	s.mu.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, s.Client), s.Auth.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering the issuer: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.provider = p
	return p, nil
}

// exchange posts form, a grant, to the token endpoint, the dashboard's JWT-SVID
// as the client's credential.
func (s *SignIn) exchange(ctx context.Context, form url.Values) (*tokens, error) {
	p, err := s.discover(ctx)
	if err != nil {
		return nil, err
	}
	assertion, err := s.Assertion(ctx, s.Auth.Issuer)
	if err != nil {
		return nil, fmt.Errorf("fetching the dashboard's JWT-SVID: %w", err)
	}
	form.Set("client_id", s.Auth.ClientID)
	form.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
	form.Set("client_assertion", assertion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint().TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code        string `json:"error"`
			Description string `json:"error_description"`
		}
		// Without a JSON body, the status alone says what failed.
		_ = json.Unmarshal(body, &e)
		err := fmt.Errorf("token request: %s: %s %s", resp.Status, e.Code, e.Description)
		if e.Code == "invalid_grant" || e.Code == "access_denied" {
			err = fmt.Errorf("%w: %w", errRejected, err)
		}
		return nil, err
	}
	var t tokens
	if err := json.Unmarshal(body, &t); err != nil {
		return nil, fmt.Errorf("token response: %w", err)
	}
	if t.Access == "" {
		return nil, errors.New("token response: no access token")
	}
	return &t, nil
}

// verify checks an ID token: signed by the issuer, for the dashboard's client,
// unexpired, and with nonce, unless it's "", as a renewed one needn't have it.
func (s *SignIn) verify(ctx context.Context, idToken, nonce string) (*identity, error) {
	p, err := s.discover(ctx)
	if err != nil {
		return nil, err
	}
	t, err := p.Verifier(&oidc.Config{ClientID: s.Auth.ClientID, Now: s.Now}).Verify(ctx, idToken)
	if err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	if nonce != "" && t.Nonce != nonce {
		return nil, errors.New("ID token: wrong nonce")
	}
	var claims struct {
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
	}
	if err := t.Claims(&claims); err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	return &identity{t.Subject, cmp.Or(claims.Name, claims.Username, t.Subject), t.Expiry}, nil
}
