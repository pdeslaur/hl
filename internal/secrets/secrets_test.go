package secrets

import "testing"

// The expected value comes from:
//
//	printf console | openssl dgst -sha256 -hmac test-key
func TestDerive(t *testing.T) {
	const want = "4305e9dc538507ac8700da6978e8892ebb3eefc91a002f23d0abeb37c7e9f84f"
	if got := HMAC("test-key", "console"); got != want {
		t.Errorf("HMAC = %s, want %s", got, want)
	}
}
