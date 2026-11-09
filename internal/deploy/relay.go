package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/chainguard-dev/clog"
)

// relay returns a writer that re-logs the agent's JSON log lines, and any
// other output of remote commands, with the host's name.
func relay(ctx context.Context, host string) io.Writer {
	return &relayWriter{ctx: ctx, log: clog.FromContext(ctx).With("host", host)}
}

type relayWriter struct {
	ctx context.Context
	log *clog.Logger
	buf []byte
}

func (w *relayWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.line(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
}

func (w *relayWriter) line(b []byte) {
	if len(bytes.TrimSpace(b)) == 0 {
		return
	}
	var rec map[string]any
	if err := json.Unmarshal(b, &rec); err != nil {
		w.log.InfoContext(w.ctx, string(b))
		return
	}
	var level slog.Level
	if s, ok := rec["level"].(string); ok {
		_ = level.UnmarshalText([]byte(s))
	}
	msg, _ := rec["msg"].(string)
	var attrs []any
	for k, v := range rec {
		if k != "time" && k != "level" && k != "msg" {
			attrs = append(attrs, k, v)
		}
	}
	w.log.Log(w.ctx, level, msg, attrs...)
}
