package secrets

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"

	//lint:ignore SA1019 bcrypt is built on blowfish; dns01proxy accepts only bcrypt.
	"golang.org/x/crypto/blowfish"
)

// bcryptCost is the cost of the hashes Bcrypt returns.
const bcryptCost = 14

// bcryptEncoding is bcrypt's base64 alphabet, without padding.
var bcryptEncoding = base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").WithPadding(base64.NoPadding)

// Bcrypt returns the bcrypt hash of HMAC(key, name), as dns01proxy's config
// holds its clients' passwords. golang.org/x/crypto/bcrypt always picks a
// random salt; this one's comes from name, so that the same key and name always
// give the same hash, and the config only changes when an account does. The
// hash shows its salt, so the salt must not depend on key, even through an
// HMAC: it would let guesses at key be checked without bcrypt's cost.
func Bcrypt(key, name string) string {
	return bcryptWithCost(key, name, bcryptCost)
}

// bcryptWithCost is Bcrypt at the given cost, which tests keep low.
func bcryptWithCost(key, name string, cost int) string {
	sum := sha256.Sum256([]byte("hl-bcrypt-salt\x00" + name))
	salt := sum[:16]
	return fmt.Sprintf("$2b$%02d$", cost) + bcryptEncoding.EncodeToString(salt) + bcryptEncoding.EncodeToString(bcryptHash([]byte(HMAC(key, name)), salt, cost))
}

// bcryptHash is the algorithm golang.org/x/crypto/bcrypt implements, for a
// password of at most 72 bytes, returning the 23 bytes the hash encodes.
func bcryptHash(password, salt []byte, cost int) []byte {
	key := append(slices.Clip(password), 0)
	c, err := blowfish.NewSaltedCipher(key, salt)
	if err != nil {
		panic(err) // the key is 1 to 73 bytes, which blowfish accepts
	}
	for range 1 << cost {
		blowfish.ExpandKey(key, c)
		blowfish.ExpandKey(salt, c)
	}
	data := []byte("OrpheanBeholderScryDoubt")
	for i := 0; i < len(data); i += 8 {
		for range 64 {
			c.Encrypt(data[i:i+8], data[i:i+8])
		}
	}
	return data[:23]
}
