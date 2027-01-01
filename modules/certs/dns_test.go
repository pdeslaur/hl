package certs

import "testing"

// TestEnvValuePart checks that a secret keeps both of the options that derive
// another from it.
func TestEnvValuePart(t *testing.T) {
	s := EnvValue{Env: "KEY", HMAC: "pi01", Bcrypt: true}.Part().Secret
	if s == nil || s.Ref != "KEY" || s.HMAC != "pi01" || !s.Bcrypt {
		t.Errorf("secret = %+v, want KEY derived with hmac and bcrypt", s)
	}
}
