package dashboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"strings"
)

const (
	chartWidth  = 400
	chartHeight = 100
)

// Sparkline dimensions, in the SVG's own units.
const (
	sparkWidth  = 120
	sparkHeight = 24
)

// cpuSparkline draws CPU percentages (0..100+, anchored at 0) as an inline SVG.
func cpuSparkline(values []float64) template.HTML {
	if len(values) < 2 {
		return ""
	}
	hi := 100.0
	for _, v := range values {
		hi = max(hi, v)
	}
	return scaledSparkline(values, 0, hi)
}

// memSparkline draws memory bytes (anchored at 0) as an inline SVG.
func memSparkline(values []float64) template.HTML {
	if len(values) < 2 {
		return ""
	}
	hi := 0.0
	for _, v := range values {
		hi = max(hi, v)
	}
	if hi <= 0 {
		hi = 1
	}
	return scaledSparkline(values, 0, hi)
}

func scaledSparkline(values []float64, lo, hi float64) template.HTML {
	span := hi - lo
	var pts strings.Builder
	for i, v := range values {
		x := float64(i) / float64(len(values)-1) * sparkWidth
		y := float64(sparkHeight)
		if span > 0 {
			clamped := max(lo, min(hi, v))
			y = sparkHeight - (clamped-lo)/span*sparkHeight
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

// cpuChart renders an interactive 1h CPU chart with a 0..100% (or higher
// 100%-step) Y-axis, X-axis timestamps, and hover-inspection metadata.
func cpuChart(points []Point) template.HTML {
	if len(points) < 2 {
		return ""
	}
	hi := 100.0
	for _, p := range points {
		hi = max(hi, p.Value)
	}
	yMax := math.Ceil(hi/100.0) * 100.0
	yTop := fmt.Sprintf("%.0f%%", yMax)
	yMid := fmt.Sprintf("%.0f%%", yMax/2)
	return renderChart(points, yMax, "percent", yTop, yMid, "0%")
}

// memChart renders an interactive 1h Memory chart anchored at 0 up to limit
// (if set) or a clean binary ceiling above the series peak.
func memChart(points []Point, limit uint64) template.HTML {
	if len(points) < 2 {
		return ""
	}
	hi := float64(limit)
	for _, p := range points {
		hi = max(hi, p.Value)
	}
	var yMax float64
	if limit > 0 && float64(limit) >= hi {
		yMax = float64(limit)
	} else {
		yMax = niceBytesCeiling(hi)
	}
	yTop := bytes(uint64(yMax))
	yMid := bytes(uint64(yMax / 2))
	return renderChart(points, yMax, "bytes", yTop, yMid, "0")
}

// niceBytesCeiling rounds a byte count, plus 15% headroom, up to a clean binary
// ceiling: a power of two or 1.5 times one, from 16 MiB (16 MiB, 24 MiB, 32 MiB,
// 48 MiB, 64 MiB, ...).
func niceBytesCeiling(v float64) float64 {
	const minCeil = 16 * 1024 * 1024 // 16 MiB
	if v <= 0 {
		return minCeil
	}
	target := v * 1.15
	// Try 1, 1.5 and 2 times the power of two at or below the target.
	exp := math.Floor(math.Log2(max(target, minCeil)))
	base := math.Pow(2, exp)
	for _, mult := range []float64{1, 1.5, 2} {
		if c := base * mult; c >= target {
			return c
		}
	}
	return base * 2
}

func renderChart(points []Point, yMax float64, unit, yTop, yMid, yBot string) template.HTML {
	tStart := points[0].Time
	tEnd := points[len(points)-1].Time
	tMid := tStart.Add(tEnd.Sub(tStart) / 2)
	tSpan := tEnd.Sub(tStart).Seconds()

	var linePts strings.Builder
	raw := make([][2]float64, 0, len(points))
	for i, p := range points {
		var x float64
		if tSpan > 0 {
			x = p.Time.Sub(tStart).Seconds() / tSpan * chartWidth
		} else {
			x = float64(i) / float64(len(points)-1) * chartWidth
		}
		clamped := max(0, min(yMax, p.Value))
		y := chartHeight - clamped/yMax*chartHeight
		if i > 0 {
			linePts.WriteByte(' ')
		}
		fmt.Fprintf(&linePts, "%.1f,%.1f", x, y)
		raw = append(raw, [2]float64{float64(p.Time.UnixMilli()), p.Value})
	}
	areaPts := fmt.Sprintf("0,%d %s %d,%d", chartHeight, linePts.String(), chartWidth, chartHeight)
	dataJSON, _ := json.Marshal(raw)

	var b strings.Builder
	fmt.Fprintf(&b,
		`<div class="chart" data-unit="%s" data-max="%.6g" data-points='%s'>`+
			`<div class="chart-main">`+
			`<div class="chart-yaxis mono"><span>%s</span><span>%s</span><span>%s</span></div>`+
			`<div class="chart-plot">`+
			`<svg class="chart-svg" viewBox="0 0 %d %d" preserveAspectRatio="none" aria-hidden="true">`+
			`<line class="chart-grid" x1="0" y1="0" x2="%d" y2="0"/>`+
			`<line class="chart-grid" x1="0" y1="%d" x2="%d" y2="%d"/>`+
			`<line class="chart-grid" x1="0" y1="%d" x2="%d" y2="%d"/>`+
			`<polygon class="chart-area" points="%s"/>`+
			`<polyline class="chart-line" points="%s"/>`+
			`</svg>`+
			`<div class="chart-crosshair" hidden></div>`+
			`<div class="chart-dot" hidden></div>`+
			`<div class="chart-tooltip mono" hidden></div>`+
			`</div>`+
			`</div>`+
			`<div class="chart-xaxis mono">`+
			`<time data-ts="%d">%s</time>`+
			`<time data-ts="%d">%s</time>`+
			`<time data-ts="%d">%s</time>`+
			`</div>`+
			`</div>`,
		unit, yMax, template.HTMLEscapeString(string(dataJSON)),
		template.HTMLEscapeString(yTop), template.HTMLEscapeString(yMid), template.HTMLEscapeString(yBot),
		chartWidth, chartHeight,
		chartWidth,
		chartHeight/2, chartWidth, chartHeight/2,
		chartHeight, chartWidth, chartHeight,
		areaPts, linePts.String(),
		tStart.UnixMilli(), tStart.UTC().Format("15:04"),
		tMid.UnixMilli(), tMid.UTC().Format("15:04"),
		tEnd.UnixMilli(), tEnd.UTC().Format("15:04"),
	)
	return template.HTML(b.String())
}
