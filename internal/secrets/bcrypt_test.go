package secrets

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestBcrypt checks the algorithm against golang.org/x/crypto/bcrypt at its
// minimum cost: each step of cost doubles the work, and Bcrypt's own cost
// takes seconds a hash under the race detector.
func TestBcrypt(t *testing.T) {
	h := bcryptWithCost("key", "anki", bcrypt.MinCost)
	if err := bcrypt.CompareHashAndPassword([]byte(h), []byte(HMAC("key", "anki"))); err != nil {
		t.Errorf("%s doesn't match the derived password: %v", h, err)
	}
	if cost, err := bcrypt.Cost([]byte(h)); err != nil || cost != bcrypt.MinCost {
		t.Errorf("cost = %d, %v; want %d", cost, err, bcrypt.MinCost)
	}
	if again := bcryptWithCost("key", "anki", bcrypt.MinCost); again != h {
		t.Errorf("Bcrypt isn't stable: %s, then %s", h, again)
	}
	if other := bcryptWithCost("key", "seerr", bcrypt.MinCost); other == h {
		t.Errorf("anki and seerr share hash %s", h)
	}

	// The hash shows its salt, which must reveal nothing about the key.
	const saltEnd = len("$2b$04$") + 22
	other := bcryptWithCost("other-key", "anki", bcrypt.MinCost)
	if other[:saltEnd] != h[:saltEnd] {
		t.Errorf("the salt depends on the key: %s and %s", h, other)
	}
	if other == h {
		t.Errorf("two keys share hash %s", h)
	}
}
