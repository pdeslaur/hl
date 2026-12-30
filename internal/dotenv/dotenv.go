// Package dotenv quotes values for the files lego reads its environment from.
package dotenv

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Quote returns v as written after NAME= in a dotenv file, such that
// godotenv v1.5.1, which lego parses its --env-file with, reads v back
// unchanged. A value that needs no quotes stays as it is. One godotenv can't
// represent is an error, which never holds v: it may be a secret.
func Quote(v string) (string, error) {
	switch {
	case strings.ContainsAny(v, "\r\n"):
		return "", errors.New("the value holds a line break")
	case strings.Contains(v, "\x00"):
		return "", errors.New("the value holds a NUL byte")
	case bare(v):
		return strings.ReplaceAll(v, "$", `\$`), nil
	// Nothing is special in single quotes, but a backslash still keeps the
	// quote after it from closing them.
	case !strings.Contains(v, "'") && !strings.HasSuffix(v, `\`):
		return "'" + v + "'", nil
	// godotenv doesn't close double quotes after an escaped backslash, and
	// strips every double quote at the end, even an escaped one.
	case !strings.HasSuffix(v, `\`) && !strings.HasSuffix(v, `"`):
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`).Replace(v) + `"`, nil
	}
	return "", errors.New("lego's env file can't hold this value: its quotes, spaces or # need quoting, which its last character prevents")
}

// bare reports whether godotenv reads v without quotes, once its $ are
// escaped: it strips spaces at the ends, takes a # after a space for a
// comment, and replaces bytes that aren't UTF-8.
func bare(v string) bool {
	if !utf8.ValidString(v) || strings.TrimSpace(v) != v || strings.HasPrefix(v, "'") || strings.HasPrefix(v, `"`) {
		return false
	}
	space := false
	for _, r := range v {
		if r == '#' && space {
			return false
		}
		space = unicode.IsSpace(r)
	}
	return true
}
