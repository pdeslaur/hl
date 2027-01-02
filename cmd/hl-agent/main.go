// Command hl-agent runs on a host as root and applies what hl sends it.
//
//	hl-agent manifest --state DIR   stdin: JSON list of paths; stdout: wire.Observed
//	hl-agent apply --state DIR [--dry-run]  stdin: tar of bundles; stdout: JSON list of wire.Report
//	hl-agent status --state DIR     stdin: JSON list of scopes; stdout: JSON list of wire.Status
//	hl-agent restart --state DIR [--scope SCOPE]  stdin, without --scope: JSON list of scopes
//	hl-agent restart --state DIR --scope SCOPE --container CONTAINER  that container alone
//	hl-agent stop --state DIR [--scope SCOPE]     stdin, without --scope: JSON list of scopes
//	hl-agent wait --state DIR --scope SCOPE       until its containers are up
//	hl-agent run-stopped --state DIR  stdin: wire.StoppedRun
//	hl-agent devid --state DIR      stdin: devid.Request; stdout: devid.Credential
//	hl-agent snapshot --state DIR [--out FILE]  stdout or FILE: wire.Snapshot
//
// Every command also takes --root DIR, which prefixes the files the agent
// manages, the state directory included. It isn't isolation: it doesn't
// cover the TPM, snapshot's --out or what the programs the agent runs change,
// such as systemctl, podman and useradd.
//
// Logs go to stderr as JSON lines, which hl relays. It exits with status 75
// when the host needs a reboot (bundle.ExitReboot), 76 when another hl-agent
// is at work (bundle.ExitLocked), and 1 on any other failure.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/chainguard-dev/clog"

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
		} else {
			clog.FromContext(ctx).Error("hl-agent failed", "error", err)
		}
		os.Exit(command.ExitStatus(err))
	}
}
