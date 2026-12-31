package transport

import "strings"

// isPipe reports whether path names a named pipe, as \\.\pipe\name, which
// ssh_config also accepts with forward slashes.
func isPipe(path string) bool {
	p := strings.ReplaceAll(path, "/", `\`)
	return len(p) > len(`\\.\pipe\`) && strings.EqualFold(p[:len(`\\.\pipe\`)], `\\.\pipe\`)
}
