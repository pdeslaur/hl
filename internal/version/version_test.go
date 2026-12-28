package version

import "testing"

func TestOlder(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"1.15.1", true},
		{"1.9.0", true},
		{"0.99.99", true},
		{"1.15.2", false},
		{"1.15.10", false},
		{"1.16.0", false},
		{"2.0.0", false},
	} {
		if got := Older(tc.v, "1.15.2"); got != tc.want {
			t.Errorf("Older(%s, 1.15.2) = %v, want %v", tc.v, got, tc.want)
		}
	}
}
