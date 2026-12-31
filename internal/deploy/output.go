package deploy

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/internal/wire"
)

var symbols = map[wire.ChangeKind]string{
	wire.Create:  "+",
	wire.Update:  "~",
	wire.Restore: "+",
	wire.Adopt:   "=",
	wire.Record:  "=",
	wire.Remove:  "-",
}

// ANSI colors for a terminal: additions green, updates yellow, removals red.
const (
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	red    = "\x1b[31m"
	reset  = "\x1b[0m"
)

var colors = map[wire.ChangeKind]string{
	wire.Create:  green,
	wire.Update:  yellow,
	wire.Restore: green,
	wire.Remove:  red,
}

// paint wraps s in color, unless color is "".
func paint(s, color string) string {
	if color == "" {
		return s
	}
	return color + s + reset
}

// paintDiff colors the lines of a Diff: removed red, added green.
func paintDiff(diff string) string {
	var b strings.Builder
	for l := range strings.Lines(diff) {
		text := strings.TrimSuffix(l, "\n")
		switch {
		case strings.HasPrefix(text, "-"):
			text = paint(text, red)
		case strings.HasPrefix(text, "+"):
			text = paint(text, green)
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String()
}

// scopeLabel names a scope on a host in output: the host for its own layer,
// or "<service> on <host>".
func scopeLabel(scope, host string) string {
	if scope == wire.ScopeHost {
		return host
	}
	return scope + " on " + host
}

// Print writes a human-readable report, colored with ANSI escapes when color
// is set. Starting a unit that is already running is not shown: only
// restarts and stops are.
func Print(w io.Writer, host string, m *Materialized, rep *wire.Report, color bool) {
	var writes, adopts, records, actions int
	var body strings.Builder
	for _, c := range rep.Changes {
		switch {
		case c.Writes():
			writes++
		case c.Kind == wire.Adopt:
			adopts++
		default:
			records++
		}
		line := fmt.Sprintf("  %s %-7s %s", symbols[c.Kind], c.Kind, c.Path)
		if c.Reason != "" {
			line += "  (" + c.Reason + ")"
		}
		if color {
			line = paint(line, colors[c.Kind])
		}
		body.WriteString(line)
		body.WriteString("\n")
		if c.Kind == wire.Update && c.Old != nil && m != nil {
			if text, ok := m.text[c.Path]; ok {
				diff := Diff(string(c.Old), string(text))
				if color {
					diff = paintDiff(diff)
				}
				body.WriteString(indent(diff, "      "))
			}
		}
	}
	for _, a := range rep.Actions {
		if !a.Changes() {
			continue
		}
		actions++
		if a.Reason != "" {
			fmt.Fprintf(&body, "  ↻ %-7s %s  (%s)\n", a.Verb, a.Unit, a.Reason)
		} else {
			fmt.Fprintf(&body, "  ↻ %-7s %s\n", a.Verb, a.Unit)
		}
	}

	verb := "applied"
	if rep.DryRun {
		verb = "planned"
	}
	name := scopeLabel(rep.Scope, host)
	switch {
	case writes == 0 && actions == 0:
		fmt.Fprintf(w, "%s: no changes", name)
	default:
		fmt.Fprintf(w, "%s: %d changes, %d unit actions %s", name, writes, actions, verb)
	}
	if adopts > 0 {
		fmt.Fprintf(w, " (%d files adopted)", adopts)
	}
	if records > 0 {
		fmt.Fprintf(w, " (%d files recorded)", records)
	}
	fmt.Fprintln(w)
	io.WriteString(w, body.String())
}

func indent(s, prefix string) string {
	if s == "" {
		return ""
	}
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	for _, l := range lines {
		if l != "" {
			b.WriteString(prefix)
			b.WriteString(l)
		}
	}
	return b.String()
}

// Diff returns a line diff of a and b: removed lines start with "-", added
// lines with "+", and up to two unchanged lines of context surround each
// change.
func Diff(a, b string) string {
	x, y := lines(a), lines(b)
	// Set aside the matching start and end, so that a small edit to a large
	// file stays cheap.
	start := 0
	for start < min(len(x), len(y)) && x[start] == y[start] {
		start++
	}
	end := 0
	for end < min(len(x), len(y))-start && x[len(x)-1-end] == y[len(y)-1-end] {
		end++
	}
	head, tail := x[:start], x[len(x)-end:]
	x, y = x[start:len(x)-end], y[start:len(y)-end]

	// lcs[i][j] is the length of the longest common subsequence of x[i:] and y[j:].
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i, v := range slices.Backward(x) {
		for j := len(y) - 1; j >= 0; j-- {
			if v == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}

	type op struct {
		kind byte // ' ', '-' or '+'
		text string
	}
	var ops []op
	for _, l := range head {
		ops = append(ops, op{' ', l})
	}
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			ops = append(ops, op{' ', x[i]})
			i++
			j++
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', x[i]})
			i++
		default:
			ops = append(ops, op{'+', y[j]})
			j++
		}
	}
	for _, l := range tail {
		ops = append(ops, op{' ', l})
	}

	const around = 2
	near := make([]bool, len(ops))
	for k, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for n := max(0, k-around); n <= min(len(ops)-1, k+around); n++ {
			near[n] = true
		}
	}
	var out strings.Builder
	gap := false
	for k, o := range ops {
		if !near[k] {
			gap = true
			continue
		}
		if gap && out.Len() > 0 {
			out.WriteString("…\n")
		}
		gap = false
		fmt.Fprintf(&out, "%c %s\n", o.kind, o.text)
	}
	return out.String()
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// PrintStatus writes one line for a scope's status, then a line for each unit
// that isn't active, or for every unit with all. With color, marks are green
// for an active unit and red for the rest and for errors.
func PrintStatus(w io.Writer, host string, st *wire.Status, all, color bool) {
	mark := func(s, c string) string {
		if !color {
			return s
		}
		return paint(s, c)
	}
	name := scopeLabel(st.Scope, host)
	var down int
	for _, u := range st.Units {
		if !u.OK() {
			down++
		}
	}
	switch {
	// Manifests written before scopes recorded their apply time have units
	// but no time.
	case st.Applied.IsZero() && len(st.Units) == 0 && len(st.Errors) == 0:
		fmt.Fprintf(w, "%s: never applied\n", name)
	case len(st.Units) == 0 && len(st.Errors) == 0:
		fmt.Fprintf(w, "%s: applied\n", name)
	case down > 0:
		fmt.Fprintf(w, "%s: %d of %d units not active\n", name, down, len(st.Units))
	default:
		fmt.Fprintf(w, "%s: %d units active\n", name, len(st.Units))
	}
	for _, u := range st.Units {
		if u.OK() && !all {
			continue
		}
		m := mark("✓", green)
		if !u.OK() {
			m = mark("✗", red)
		}
		state := u.Active
		if u.Sub != "" && u.Sub != u.Active {
			state += " (" + u.Sub + ")"
		}
		fmt.Fprintf(w, "  %s %-36s %s\n", m, u.Name, state)
	}
	for _, e := range st.Errors {
		fmt.Fprintf(w, "  %s %s\n", mark("!", red), e)
	}
}

// Changed reports whether applying rep's bundle would do anything: change,
// adopt or record a file, or act on a unit beyond starting a running one.
func Changed(rep *wire.Report) bool {
	return len(rep.Changes) > 0 || slices.ContainsFunc(rep.Actions, wire.Action.Changes)
}
