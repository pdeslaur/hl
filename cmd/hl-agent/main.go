// Command hl-agent runs on a host as root and applies what hl sends it.
//
//	hl-agent manifest --state DIR   stdin: JSON list of paths; stdout: wire.Observed
//	hl-agent apply --state DIR      stdin: tar of bundles; stdout: JSON list of wire.Report
//	hl-agent status --state DIR     stdin: JSON list of scopes; stdout: JSON list of wire.Status
//	hl-agent restart --state DIR    stdin: JSON list of scopes
//	hl-agent stop --state DIR       stdin: JSON list of scopes
//	hl-agent run-stopped --state DIR  stdin: wire.StoppedRun
//	hl-agent devid --state DIR      stdin: devid.Request; stdout: devid.Credential
//	hl-agent snapshot --state DIR [--out FILE]  stdout or FILE: wire.Snapshot
//
// Logs go to stderr as JSON lines, which hl relays.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent"
	"github.com/pdeslaur/hl/internal/agent/command"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx = clog.WithLogger(ctx, clog.New(slog.NewJSONHandler(os.Stderr, nil)))

	if err := command.Run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if errors.Is(err, agent.ErrReboot) {
			clog.FromContext(ctx).Info("waiting for a reboot", "reason", err)
			os.Exit(bundle.ExitReboot)
		}
		clog.FromContext(ctx).Error("hl-agent failed", "error", err)
		os.Exit(1)
	}
}
