package dashboard

import (
	"fmt"
	"html/template"
	"strings"
)

// Sparkline dimensions, in the SVG's own units.
const (
	sparkWidth  = 120
	sparkHeight = 24
)

// sparkline draws values, oldest first, as an SVG polyline scaled to their
// range, or nothing with fewer than two.
func sparkline(values []float64) template.HTML {
	if len(values) < 2 {
		return ""
	}
	lo, hi := values[0], values[0]
	for _, v := range values {
		lo, hi = min(lo, v), max(hi, v)
	}
	span := hi - lo
	var pts strings.Builder
	for i, v := range values {
		x := float64(i) / float64(len(values)-1) * sparkWidth
		y := float64(sparkHeight) / 2
		if span > 0 {
			y = sparkHeight - (v-lo)/span*sparkHeight
		}
		if i > 0 {
			pts.WriteByte(' ')
		}
		fmt.Fprintf(&pts, "%.1f,%.1f", x, y)
	}
	return template.HTML(fmt.Sprintf(
		`<svg class="spark" viewBox="0 0 %d %d" preserveAspectRatio="none" aria-hidden="true"><polyline points="%s"/></svg>`,
		sparkWidth, sparkHeight, pts.String()))
}
