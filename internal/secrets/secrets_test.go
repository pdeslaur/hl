package secrets

import "testing"

// The expected value comes from:
//
//	printf kvm01 | openssl dgst -sha256 -hmac test-key
func TestDerive(t *testing.T) {
	const want = "027edca8e1ba66dfd3252cfdeb1df9a066411cb7e97443e7b4da14a6131647e2"
	if got := Derive("test-key", "kvm01"); got != want {
		t.Errorf("Derive = %s, want %s", got, want)
	}
}
