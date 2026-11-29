// Package console is a log/slog handler for a person at a terminal: the time,
// the host a line is about, padded so messages line up, then the message and
// its attributes. Levels show as colors rather than labels: errors red,
// warnings, which ask for attention, bold yellow, debug lines dim.
package console

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chainguard-dev/clog"
)

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	yellow = "\x1b[33m"
)

// minWidth is the narrowest host column: a short name, like node01.
const minWidth = 6

// Handler writes records as lines to a writer.
type Handler struct {
	shared *shared
	level  slog.Leveler
	color  bool
	host   string
	attrs  []slog.Attr
	group  string
}

// shared is the state every handler derived from one New shares.
type shared struct {
	mu sync.Mutex
	w  io.Writer
	// width is the widest host printed so far, at least minWidth.
	width int
	// waits are the lines Wait shows until they're done, oldest first; the
	// oldest is drawn, animated, below everything else logged.
	waits []*wait
	// frame is the animation's step, and animating whether it runs.
	frame     int
	animating bool
}

// wait is a line Wait shows.
type wait struct {
	host, msg string
	start     time.Time
}

// spinner animates a waiting line, a frame every tick.
var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const tick = 100 * time.Millisecond

// New returns a handler writing to w the records at level or above, in color
// when color is true.
func New(w io.Writer, level slog.Leveler, color bool) *Handler {
	return &Handler{shared: &shared{w: w, width: minWidth}, level: level, color: color}
}

// IsTerminal reports whether f is a terminal, and color is wanted: NO_COLOR
// unset.
func IsTerminal(f *os.File) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func (h *Handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = slices.Clip(h.attrs)
	for _, a := range attrs {
		if h.group == "" && a.Key == "host" {
			c.host = a.Value.String()
			continue
		}
		c.attrs = append(c.attrs, h.qualify(a))
	}
	return &c
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.group = h.qualifyKey(name)
	return &c
}

func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	host := h.host
	attrs := slices.Clip(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		if h.group == "" && a.Key == "host" {
			host = a.Value.String()
			return true
		}
		attrs = append(attrs, h.qualify(a))
		return true
	})

	h.shared.mu.Lock()
	defer h.shared.mu.Unlock()
	return h.writeAbove(h.line(r.Time, host, r.Level, r.Message, attrs))
}

// line formats one line: the time, the host padded to the widest so far, then
// the message colored by level and its attributes. The caller holds the lock.
func (h *Handler) line(t time.Time, host string, level slog.Level, msg string, attrs []slog.Attr) string {
	h.shared.width = max(h.shared.width, len(host))

	var b strings.Builder
	b.WriteString(h.paint(dim, t.Format("15:04:05")))
	b.WriteString(" ")
	b.WriteString(fmt.Sprintf("%-*s", h.shared.width, host))
	b.WriteString("  ")
	switch {
	case level >= slog.LevelError:
		b.WriteString(h.paint(red, msg))
	case level >= slog.LevelWarn:
		b.WriteString(h.paint(bold+yellow, msg))
	case level < slog.LevelInfo:
		b.WriteString(h.paint(dim, msg))
	default:
		b.WriteString(msg)
	}
	for _, a := range attrs {
		if a.Equal(slog.Attr{}) {
			continue
		}
		b.WriteString(" ")
		b.WriteString(h.paint(dim, a.Key+"="))
		v := quote(a.Value.String())
		if level >= slog.LevelError {
			v = h.paint(red, v)
		}
		b.WriteString(v)
	}
	return b.String()
}

// writeAbove writes a line above the waiting line, if one is drawn, and draws
// it again below. The caller holds the lock.
func (h *Handler) writeAbove(line string) error {
	s := line + "\n"
	if len(h.shared.waits) > 0 {
		s = clearLine + s + h.waitLine()
	}
	_, err := io.WriteString(h.shared.w, s)
	return err
}

// clearLine returns the cursor to the start of the line and erases it.
const clearLine = "\r\x1b[2K"

// waitLine is the oldest waiting line, its spinner at the current frame, and
// how many more wait behind it. The caller holds the lock.
func (h *Handler) waitLine() string {
	w := h.shared.waits[0]
	msg := w.msg + " " + spinner[h.shared.frame%len(spinner)]
	if more := len(h.shared.waits) - 1; more > 0 {
		msg += fmt.Sprintf(" (and %d more)", more)
	}
	return h.line(w.start, w.host, slog.LevelWarn, msg, nil)
}

// Wait shows msg until done is called with how the wait ended, a line
// replacing it, logged as an error when err isn't nil. On a terminal, msg is
// drawn below everything else, a spinner animating it, and done's line takes
// its place; elsewhere, msg is logged as a warning, then done's line after
// it.
func Wait(log *clog.Logger, msg string) (done func(line string, err error)) {
	h, ok := log.Handler().(*Handler)
	if !ok || !h.color {
		log.Warn(msg)
		return func(line string, err error) {
			if err != nil {
				log.Error(line, "error", err)
				return
			}
			log.Info(line)
		}
	}
	return h.wait(msg)
}

// animate draws the waiting line's next frame every tick, until no line
// waits.
func (h *Handler) animate() {
	s := h.shared
	t := time.NewTicker(tick)
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		if len(s.waits) == 0 {
			s.animating = false
			s.mu.Unlock()
			return
		}
		s.frame++
		io.WriteString(s.w, clearLine+h.waitLine())
		s.mu.Unlock()
	}
}

func (h *Handler) wait(msg string) func(string, error) {
	s := h.shared
	w := &wait{host: h.host, msg: msg, start: time.Now()}
	s.mu.Lock()
	s.waits = append(s.waits, w)
	io.WriteString(s.w, clearLine+h.waitLine())
	// One animation runs while any line waits, stopping once none are left.
	if !s.animating {
		s.animating = true
		go h.animate()
	}
	s.mu.Unlock()

	return func(line string, err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.waits = slices.DeleteFunc(s.waits, func(o *wait) bool { return o == w })
		level, attrs := slog.LevelInfo, []slog.Attr(nil)
		if err != nil {
			level, attrs = slog.LevelError, []slog.Attr{slog.Any("error", err)}
		}
		io.WriteString(s.w, clearLine)
		h.writeAbove(h.line(time.Now(), w.host, level, line, attrs))
	}
}

// qualify prefixes an attribute's key with the handler's group, and resolves
// its value.
func (h *Handler) qualify(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	a.Key = h.qualifyKey(a.Key)
	return a
}

func (h *Handler) qualifyKey(key string) string {
	if h.group == "" {
		return key
	}
	return h.group + "." + key
}

func (h *Handler) paint(code, s string) string {
	if !h.color || s == "" {
		return s
	}
	return code + s + reset
}

// quote quotes a value that would be ambiguous bare: empty, or holding
// spaces, quotes or an equals sign.
func quote(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n\"=") {
		return strconv.Quote(s)
	}
	return s
}
