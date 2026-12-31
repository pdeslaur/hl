package deploy

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/chainguard-dev/clog"
)

func TestRelay(t *testing.T) {
	type record = map[string]any
	for _, tc := range []struct {
		name   string
		writes []string
		want   []record
	}{
		{
			name: "JSON line keeps its level, message and attributes",
			writes: []string{
				`{"time":"2026-01-02T03:04:05Z","level":"ERROR","msg":"unit failed","unit":"web.service","attempts":3}` + "\n",
			},
			want: []record{
				{"level": "ERROR", "msg": "unit failed", "host": "pi01", "unit": "web.service", "attempts": 3.0},
			},
		},
		{
			name: "line split across writes is logged once",
			writes: []string{
				`{"level":"WA`,
				`RN","msg":"disk al`,
				`most full"}`,
				"\n",
			},
			want: []record{
				{"level": "WARN", "msg": "disk almost full", "host": "pi01"},
			},
		},
		{
			name: "lines in one write are logged separately",
			writes: []string{
				`{"level":"DEBUG","msg":"one"}` + "\n" + `{"level":"INFO","msg":"two"}` + "\n" + `{"level":"WARN","msg":"th`,
				`ree"}` + "\n",
			},
			want: []record{
				{"level": "DEBUG", "msg": "one", "host": "pi01"},
				{"level": "INFO", "msg": "two", "host": "pi01"},
				{"level": "WARN", "msg": "three", "host": "pi01"},
			},
		},
		{
			name:   "plain text is logged as info",
			writes: []string{"installing hl-agent\n"},
			want: []record{
				{"level": "INFO", "msg": "installing hl-agent", "host": "pi01"},
			},
		},
		{
			name:   "blank lines are skipped",
			writes: []string{"\n", "before\n\n \t\r\nafter\n"},
			want: []record{
				{"level": "INFO", "msg": "before", "host": "pi01"},
				{"level": "INFO", "msg": "after", "host": "pi01"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			handler := slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})
			w := relay(clog.WithLogger(t.Context(), clog.New(handler)), "pi01")
			for _, s := range tc.writes {
				if n, err := io.WriteString(w, s); err != nil || n != len(s) {
					t.Fatalf("Write(%q) = %d, %v; want %d, nil", s, n, err, len(s))
				}
			}

			var got []record
			for dec := json.NewDecoder(&logs); ; {
				var rec record
				if err := dec.Decode(&rec); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				delete(rec, "time") // when hl logged it
				got = append(got, rec)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("logged records:\n got %v\nwant %v", got, tc.want)
			}
		})
	}
}
