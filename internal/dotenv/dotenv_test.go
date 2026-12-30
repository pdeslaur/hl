package dotenv

import (
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func TestQuote(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"ordinary", "v1.0-abc_DEF/ghi+jkl=", "v1.0-abc_DEF/ghi+jkl="},
		{"inner space, quotes and backslash", `a b"c'd\e`, `a b"c'd\e`},
		{"hash after no space", "#a#b", "#a#b"},
		{"dollar", "p$ABC", `p\$ABC`},
		{"bcrypt hash", "$2b$14$abc", `\$2b\$14\$abc`},
		{"hash after a space", "pa #ss", "'pa #ss'"},
		{"space at an end", " $a ", "' $a '"},
		{"leading double quote", `"a"`, `'"a"'`},
		{"not UTF-8", "a\xff", "'a\xff'"},
		{"leading single quote", `'a"\$b`, `"'a\"\\\$b"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Quote(tc.in)
			if err != nil || got != tc.want {
				t.Errorf("Quote(%q) = %q, %v, want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestQuoteRefuses(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"hunter2\nHTTPS_PROXY=http://evil", "line break"},
		{"hunter2\n", "line break"},
		{"hunter2\r", "line break"},
		{"hunter2\x00", "NUL"},
		{`hunter2 #\`, "can't hold"},
		{`'hunter2"`, "can't hold"},
	} {
		got, err := Quote(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Quote(%q) = %q, %v, want an error with %q and without the value", tc.in, got, err, tc.want)
		}
	}
}

// TestQuoteReadBack reads every short string of an alphabet of special
// characters back with lego's parser, between two other variables.
func TestQuoteReadBack(t *testing.T) {
	alphabet := []string{"a", "A", "n", "é", `\`, `"`, "'", "$", "#", " ", "\t", "\u00a0", "{", "(", "\xff"}
	var check func(v string, more int)
	check = func(v string, more int) {
		if q, err := Quote(v); err == nil {
			env, err := godotenv.UnmarshalBytes([]byte("A=before\nV=" + q + "\nZ=after\n"))
			if err != nil || len(env) != 3 || env["A"] != "before" || env["V"] != v || env["Z"] != "after" {
				t.Fatalf("Quote(%q) = %q, read back as %q, %v", v, q, env, err)
			}
		}
		if more == 0 {
			return
		}
		for _, c := range alphabet {
			check(v+c, more-1)
		}
	}
	check("", 4)
}
