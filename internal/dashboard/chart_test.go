package dashboard

import (
	"strings"
	"testing"
	"time"
)

func TestCPUChartFixedScale(t *testing.T) {
	pts := []Point{
		{Time: t0.Add(-time.Hour), Value: 0.5},
		{Time: t0, Value: 10},
	}
	got := string(cpuChart(pts))
	for _, want := range []string{
		`data-unit="percent"`,
		`data-max="100"`,
		`<span>100%</span><span>50%</span><span>0%</span>`,
		`11:00`, `11:30`, `12:00`,
		`chart-tooltip`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cpuChart lacks %q:\n%s", want, got)
		}
	}

	// Multi-core usage above 100% scales up in clean 100% steps.
	pts[1].Value = 145
	if got := string(cpuChart(pts)); !strings.Contains(got, `data-max="200"`) || !strings.Contains(got, `<span>200%</span><span>100%</span><span>0%</span>`) {
		t.Errorf("multi-core cpuChart = %s", got)
	}
}

func TestMemChartScale(t *testing.T) {
	pts := []Point{
		{Time: t0.Add(-time.Hour), Value: 200 << 20},
		{Time: t0, Value: 250 << 20},
	}
	// Without a limit, rounds up above peak (250 MiB * 1.15 = 287.5 -> 384 MiB).
	got := string(memChart(pts, 0))
	if !strings.Contains(got, `data-unit="bytes"`) || !strings.Contains(got, `384.0 MiB`) || !strings.Contains(got, `<span>0</span>`) {
		t.Errorf("memChart without limit = %s", got)
	}

	// With an explicit cgroup limit, uses that limit as the Y-axis ceiling.
	got = string(memChart(pts, 512<<20))
	if !strings.Contains(got, `512.0 MiB`) || !strings.Contains(got, `256.0 MiB`) {
		t.Errorf("memChart with 512 MiB limit = %s", got)
	}
}

func TestAnchoredSparklines(t *testing.T) {
	// 10% CPU on a 0..100 scale sits at y = 24 - 2.4 = 21.6, not at the top.
	got := string(cpuSparkline([]float64{0, 10}))
	if !strings.Contains(got, `points="0.0,24.0 120.0,21.6"`) {
		t.Errorf("cpuSparkline = %s", got)
	}
	// Memory sparkline anchored at 0: 50 and 100 sit at y=12 and y=0.
	got = string(memSparkline([]float64{50, 100}))
	if !strings.Contains(got, `points="0.0,12.0 120.0,0.0"`) {
		t.Errorf("memSparkline = %s", got)
	}
	// One value makes no line.
	if got := cpuSparkline([]float64{1}); got != "" {
		t.Errorf("cpuSparkline of one value = %q, want nothing", got)
	}
	if got := memSparkline([]float64{1}); got != "" {
		t.Errorf("memSparkline of one value = %q, want nothing", got)
	}
}
