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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent"
	"github.com/pdeslaur/hl/internal/agent/initd"
	"github.com/pdeslaur/hl/internal/agent/systemd"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/wire"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx = clog.WithLogger(ctx, clog.New(slog.NewJSONHandler(os.Stderr, nil)))

	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if errors.Is(err, agent.ErrReboot) {
			clog.FromContext(ctx).Info("waiting for a reboot", "reason", err)
			os.Exit(bundle.ExitReboot)
		}
		clog.FromContext(ctx).Error("hl-agent failed", "error", err)
		os.Exit(1)
	}
}

// tpmDevice is the kernel's resource manager, which flushes what a client
// leaves loaded.
const tpmDevice = "/dev/tpmrm0"

func usage() error {
	return fmt.Errorf("usage: hl-agent manifest|apply|status|restart|stop|run-stopped|devid|snapshot --state DIR [--root DIR] [--dry-run] [--out FILE]")
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return usage()
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	state := fs.String("state", "", "state directory, e.g. /userdata/hl")
	root := fs.String("root", "/", "prefix for every path")
	dryRun := fs.Bool("dry-run", false, "report changes without applying them")
	out := fs.String("out", "", "snapshot: the file to write, replaced whole, instead of stdout")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *state == "" {
		return usage()
	}

	self, err := selfSHA256()
	if err != nil {
		return err
	}
	a := &agent.Agent{
		Root:     *root,
		StateDir: *state,
		Drivers: map[bundle.Init]agent.Driver{
			bundle.InitD:   initd.Driver{Root: *root},
			bundle.Systemd: systemd.Driver{Exec: agent.OS{}.Run, Output: output, LookupUser: agent.OS{}.LookupUser},
		},
		System: agent.OS{},
		SHA256: self,
		Settle: time.Minute,
	}

	switch cmd {
	case "manifest":
		paths, err := decode[[]string](stdin, "paths")
		if err != nil {
			return err
		}
		obs, err := a.Observe(ctx, paths)
		return encode(stdout, obs, err)

	case "status":
		scopes, err := decode[[]string](stdin, "scopes")
		if err != nil {
			return err
		}
		statuses, err := a.Status(ctx, scopes)
		return encode(stdout, statuses, err)

	case "snapshot":
		snap, err := a.Snapshot(ctx, time.Now())
		if err == nil && *out != "" {
			return agent.WriteSnapshot(*out, snap)
		}
		return encode(stdout, snap, err)

	case "restart":
		scopes, err := decode[[]string](stdin, "scopes")
		if err != nil {
			return err
		}
		return a.Restart(ctx, scopes)

	case "stop":
		scopes, err := decode[[]string](stdin, "scopes")
		if err != nil {
			return err
		}
		return a.Stop(ctx, scopes)

	case "run-stopped":
		r, err := decode[wire.StoppedRun](stdin, "the unit to run")
		if err != nil {
			return err
		}
		return a.RunStopped(ctx, r)

	case "devid":
		return provisionDevID(stdin, stdout)

	case "apply":
		return apply(ctx, a, stdin, stdout, *dryRun)

	default:
		return usage()
	}
}

// decode reads a command's JSON request, which what names in errors. An empty
// request is an error.
func decode[T any](r io.Reader, what string) (T, error) {
	var v T
	if err := json.NewDecoder(r).Decode(&v); err != nil {
		return v, fmt.Errorf("decoding %s: %w", what, err)
	}
	return v, nil
}

// encode writes a command's result as JSON, unless the command failed with
// err, which it returns.
func encode(w io.Writer, v any, err error) error {
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(v)
}

// provisionDevID provisions the host's DevID, for x509pop or in its TPM, as
// the request on stdin asks.
func provisionDevID(stdin io.Reader, stdout io.Writer) error {
	r, err := decode[devid.Request](stdin, "the DevID request")
	if err != nil {
		return err
	}
	if r.X509Pop {
		c, err := devid.ProvisionX509Pop(devid.X509PopDir, r)
		return encode(stdout, c, err)
	}
	tpm, err := openTPM(tpmDevice)
	if err != nil {
		return fmt.Errorf("opening the TPM: %w", err)
	}
	defer tpm.Close()
	c, err := devid.Provision(tpm, r)
	return encode(stdout, c, err)
}

// apply reconciles the host with the bundles on stdin. It prints the reports
// even when that fails, if there are any.
func apply(ctx context.Context, a *agent.Agent, stdin io.Reader, stdout io.Writer, dryRun bool) error {
	bundles, blobs, err := wire.ReadApply(stdin)
	if err != nil {
		return err
	}
	reps, applyErr := a.Reconcile(ctx, bundles, blobs, dryRun)
	if err := blobs.Drain(); err != nil && applyErr == nil {
		applyErr = err
	}
	if reps != nil {
		if err := json.NewEncoder(stdout).Encode(reps); err != nil {
			return err
		}
	}
	return applyErr
}

func selfSHA256() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return agent.OS{}.Command(ctx, nil, name, args...)
}
