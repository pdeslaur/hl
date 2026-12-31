//go:build !windows

package agent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQuery(t *testing.T) {
	out, err := OS{}.Query(t.Context(), "sh", "-c", "echo out; echo err >&2")
	if err != nil || string(out) != "out\n" {
		t.Errorf("Query = %q, %v, want stdout alone", out, err)
	}
	_, err = OS{}.Query(t.Context(), "sh", "-c", "echo why >&2; exit 3")
	if err == nil || !strings.HasSuffix(err.Error(), ": exit status 3: why") {
		t.Errorf("err = %v, want the exit status and stderr", err)
	}
}

// podman inspect's arguments are IDs that the service's user may make up.
func TestQueryLimitsArgumentsInError(t *testing.T) {
	args := append([]string{"-c", "echo why >&2; exit 3"}, slices.Repeat([]string{"0123456"}, 10_000)...)
	_, err := OS{}.Query(t.Context(), "sh", args...)
	if err == nil || !strings.HasPrefix(err.Error(), "sh -c echo why") || !strings.HasSuffix(err.Error(), "...: exit status 3: why") {
		t.Fatalf("err = %.200v, want the command's start, the exit status and stderr", err)
	}
	if n := len(err.Error()); n > maxQueryArgs+100 {
		t.Errorf("the error is %d bytes long", n)
	}
}

// Each command would outlast the test, or fill the memory, without a limit.
func TestQueryLimits(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		timeout      time.Duration
		want         error
	}{
		{"stopped", "kill -STOP $$", 200 * time.Millisecond, errQueryTimeout},
		{"stopped, with a child holding the output", "sleep 60 & kill -STOP $$", 200 * time.Millisecond, errQueryTimeout},
		{"exits, with a child holding the output", "sleep 60 &", time.Minute, exec.ErrWaitDelay},
		{"endless output", "exec yes", time.Minute, errQueryOutput},
		{"endless output, ignoring SIGPIPE", "trap '' PIPE; while :; do echo yyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyy; done", time.Minute, errQueryOutput},
		{"endless stderr", "exec yes >&2", 200 * time.Millisecond, errQueryTimeout},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), tt.timeout)
			defer cancel()
			start := time.Now()
			_, err := OS{}.Query(ctx, "sh", "-c", tt.script)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if n := len(err.Error()); n > maxQueryStderr+1024 {
				t.Errorf("the error is %d bytes long", n)
			}
			if took := time.Since(start); took > 30*time.Second {
				t.Errorf("took %s", took)
			}
		})
	}
}
