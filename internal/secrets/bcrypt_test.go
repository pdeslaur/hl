package secrets

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestBcrypt(t *testing.T) {
	h := Bcrypt("key", "anki")
	if err := bcrypt.CompareHashAndPassword([]byte(h), []byte(Derive("key", "anki"))); err != nil {
		t.Errorf("%s doesn't match the derived password: %v", h, err)
	}
	if cost, err := bcrypt.Cost([]byte(h)); err != nil || cost != bcryptCost {
		t.Errorf("cost = %d, %v; want %d", cost, err, bcryptCost)
	}
	if again := Bcrypt("key", "anki"); again != h {
		t.Errorf("Bcrypt isn't stable: %s, then %s", h, again)
	}
	if other := Bcrypt("key", "seerr"); other == h {
		t.Errorf("anki and seerr share hash %s", h)
	}
}
