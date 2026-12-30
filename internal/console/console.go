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
	// uploads are the lines Upload shows until they're done, oldest first,
	// drawn below everything else logged.
	uploads []*upload
	// waits are the lines Wait shows until they're done, oldest first; the
	// oldest is drawn, animated, below the uploads.
	waits []*wait
	// drawn is how many of those lines are on the terminal.
	drawn int
	// frame is the animation's step, and animating whether it runs.
	frame     int
	animating bool
}

// wait is a line Wait shows.
type wait struct {
	host, msg string
	start     time.Time
}

// upload is a line Upload shows.
type upload struct {
	host, msg   string
	start       time.Time
	sent, total int64
	// rate is the bytes per second between the last two samples, taken every
	// sampleEvery, so it drops to zero when an upload stalls. sampled is when
	// the last was, and sampledSent what was sent by then.
	rate        int64
	sampled     time.Time
	sampledSent int64
}

// sampleEvery is long enough to smooth over a slow connection's bursts.
const sampleEvery = 3 * time.Second

// spinner animates a waiting line, a frame every tick.
var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const tick = 100 * time.Millisecond

// New returns a handler writing to w the records at level or above. When color
// is true, it writes in color, and Upload and Wait draw live lines.
func New(w io.Writer, level slog.Leveler, color bool) *Handler {
	return &Handler{shared: &shared{w: w, width: minWidth}, level: level, color: color}
}

// IsTerminal reports whether f is a terminal, whether or not color is wanted.
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// UseColor reports whether to color what is written to f: when it is a
// terminal, unless NO_COLOR is set (no-color.org).
func UseColor(f *os.File) bool {
	return os.Getenv("NO_COLOR") == "" && IsTerminal(f)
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

// writeAbove writes a line above the live lines, if any are drawn, and draws
// them again below. The caller holds the lock.
func (h *Handler) writeAbove(line string) error {
	_, err := io.WriteString(h.shared.w, h.erase()+line+"\n"+h.live())
	return err
}

// clearLine returns the cursor to the start of the line and erases it, and
// clearUp then does the same to the line above.
const (
	clearLine = "\r\x1b[2K"
	clearUp   = "\x1b[1A\x1b[2K"
)

// erase clears the live lines on the terminal. The caller holds the lock.
func (h *Handler) erase() string {
	n := h.shared.drawn
	h.shared.drawn = 0
	if n == 0 {
		return ""
	}
	return clearLine + strings.Repeat(clearUp, n-1)
}

// live is the lines to draw below everything logged: each upload, then the
// oldest wait. The cursor stays at the end of the last. The caller holds the
// lock.
func (h *Handler) live() string {
	var lines []string
	for _, u := range h.shared.uploads {
		lines = append(lines, h.uploadLine(u, time.Now()))
	}
	if len(h.shared.waits) > 0 {
		lines = append(lines, h.waitLine())
	}
	h.shared.drawn = len(lines)
	return strings.Join(lines, "\n")
}

// redraw draws the live lines in place, and keeps them animated until none are
// left. The caller holds the lock.
func (h *Handler) redraw() {
	s := h.shared
	io.WriteString(s.w, h.erase()+h.live())
	if s.drawn > 0 && !s.animating {
		s.animating = true
		go h.animate()
	}
}

// uploadLine is an upload's progress and its speed at now. The caller holds
// the lock.
func (h *Handler) uploadLine(u *upload, now time.Time) string {
	if d := now.Sub(u.sampled); d >= sampleEvery {
		u.rate = int64(float64(u.sent-u.sampledSent) / d.Seconds())
		u.sampled, u.sampledSent = now, u.sent
	}
	const mb = 1e6
	msg := fmt.Sprintf("%s %3d%% %.1f/%.1f MB", u.msg, 100*u.sent/max(u.total, 1), float64(u.sent)/mb, float64(u.total)/mb)
	switch {
	case u.sent >= u.total:
		msg += ", waiting for the host"
	case u.sampled != u.start:
		msg += fmt.Sprintf(" %d kB/s", u.rate/1000)
	}
	return h.line(u.start, u.host, slog.LevelInfo, msg, nil)
}

// Upload returns r, showing how much of its total bytes is read until done is
// called. When log's handler writes in color, that is a line drawn below
// everything else; otherwise, nothing. What is read runs ahead of what the
// host received by what the connection buffers.
func Upload(log *clog.Logger, msg string, r io.Reader, total int64) (_ io.Reader, done func()) {
	h, ok := log.Handler().(*Handler)
	if !ok || !h.color {
		return r, func() {}
	}
	s := h.shared
	now := time.Now()
	u := &upload{host: h.host, msg: msg, start: now, sampled: now, total: total}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploads = append(s.uploads, u)
	h.redraw()
	return &uploadReader{r: r, s: s, u: u}, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.uploads = slices.DeleteFunc(s.uploads, func(o *upload) bool { return o == u })
		h.redraw()
	}
}

// uploadReader counts what is read from r. The animation draws it.
type uploadReader struct {
	r io.Reader
	s *shared
	u *upload
}

func (r *uploadReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.u.sent += int64(n)
	return n, err
}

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
// replacing it, logged as an error when err isn't nil. When log's handler
// writes in color, msg is drawn below everything else, a spinner animating it,
// and done's line takes its place; otherwise, msg is logged as a warning, then
// done's line after it.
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

// animate draws the live lines' next frame every tick, until none are left.
func (h *Handler) animate() {
	s := h.shared
	t := time.NewTicker(tick)
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		if len(s.uploads)+len(s.waits) == 0 {
			s.animating = false
			s.mu.Unlock()
			return
		}
		s.frame++
		h.redraw()
		s.mu.Unlock()
	}
}

func (h *Handler) wait(msg string) func(string, error) {
	s := h.shared
	w := &wait{host: h.host, msg: msg, start: time.Now()}
	s.mu.Lock()
	s.waits = append(s.waits, w)
	h.redraw()
	s.mu.Unlock()

	return func(line string, err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.waits = slices.DeleteFunc(s.waits, func(o *wait) bool { return o == w })
		level, attrs := slog.LevelInfo, []slog.Attr(nil)
		if err != nil {
			level, attrs = slog.LevelError, []slog.Attr{slog.Any("error", err)}
		}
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
