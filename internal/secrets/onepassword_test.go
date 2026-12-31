package secrets

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/1password/onepassword-sdk-go"
)

type opResponse = onepassword.Response[onepassword.ResolvedReference, onepassword.ResolveReferenceError]

func TestSecretValues(t *testing.T) {
	resolved := func(secret string) opResponse {
		return opResponse{Content: &onepassword.ResolvedReference{Secret: secret}}
	}
	itemNotFound := opResponse{Error: &onepassword.ResolveReferenceError{
		Type: onepassword.ResolveReferenceErrorTypeVariantItemNotFound,
	}}

	tests := []struct {
		name      string
		refs      []string
		responses map[string]opResponse
		want      map[string]string
		wantErr   string
	}{
		{
			name: "every reference resolved",
			refs: []string{"op://lab/anki/key", "op://lab/seerr/key"},
			responses: map[string]opResponse{
				"op://lab/anki/key":  resolved("hunter2"),
				"op://lab/seerr/key": resolved("s3cret"),
			},
			want: map[string]string{
				"op://lab/anki/key":  "hunter2",
				"op://lab/seerr/key": "s3cret",
			},
		},
		{
			name:      "error",
			refs:      []string{"op://lab/anki/key"},
			responses: map[string]opResponse{"op://lab/anki/key": itemNotFound},
			wantErr:   "resolving secrets: [op://lab/anki/key: itemNotFound]",
		},
		{
			name:    "no response",
			refs:    []string{"op://lab/anki/key"},
			wantErr: "resolving secrets: [op://lab/anki/key: no response]",
		},
		{
			name:      "empty response",
			refs:      []string{"op://lab/anki/key"},
			responses: map[string]opResponse{"op://lab/anki/key": {}},
			wantErr:   "resolving secrets: [op://lab/anki/key: empty response]",
		},
		{
			name: "several failures among successes",
			refs: []string{"op://lab/d/key", "op://lab/c/key", "op://lab/a/key", "op://lab/e/key", "op://lab/b/key"},
			responses: map[string]opResponse{
				"op://lab/a/key": {},
				"op://lab/b/key": resolved("hunter2"),
				"op://lab/d/key": itemNotFound,
				"op://lab/e/key": resolved("s3cret"),
			},
			wantErr: "resolving secrets: [op://lab/a/key: empty response op://lab/c/key: no response op://lab/d/key: itemNotFound]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := secretValues(tt.refs, onepassword.ResolveAllResponse{IndividualResponses: tt.responses})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("err = %v, want %q", err, tt.wantErr)
				}
				if got != nil {
					t.Errorf("values = %v, want none", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("values = %v, want %v", got, tt.want)
			}
		})
	}
}

// Neither case reaches the 1Password app.
func TestOnePasswordWithoutAccount(t *testing.T) {
	got, err := OnePassword{}.ResolveAll(context.Background(), nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("no references: %v, %v; want an empty map and no error", got, err)
	}

	got, err = OnePassword{}.ResolveAll(context.Background(), []string{"op://lab/anki/key"})
	if err == nil || !strings.Contains(err.Error(), "OP_ACCOUNT") {
		t.Errorf("err = %v, want OP_ACCOUNT named", err)
	}
	if got != nil {
		t.Errorf("values = %v, want none", got)
	}
}
