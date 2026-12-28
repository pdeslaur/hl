// Package version compares the versions of the programs hl needs. It depends
// only on the standard library so the agent stays small.
package version

import (
	"strconv"
	"strings"
)

// Older reports whether version v, x.y.z, is older than min.
func Older(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range 3 {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}
