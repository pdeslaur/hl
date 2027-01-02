// Package command runs hl-agent's commands.
package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/agent"
	"github.com/pdeslaur/hl/internal/agent/initd"
	"github.com/pdeslaur/hl/internal/agent/systemd"
	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/wire"
)

// tpmDevice is the kernel's resource manager, which flushes what a client
// leaves loaded.
const tpmDevice = "/dev/tpmrm0"

func usage() error {
	return fmt.Errorf("usage: hl-agent manifest|status|run-stopped|devid --state DIR [--root DIR], hl-agent restart --state DIR [--root DIR] [--scope SCOPE [--container CONTAINER]], hl-agent stop --state DIR [--root DIR] [--scope SCOPE], hl-agent wait --state DIR [--root DIR] --scope SCOPE, hl-agent apply --state DIR [--root DIR] [--dry-run] or hl-agent snapshot --state DIR [--root DIR] [--out FILE]")
}

// ExitStatus returns the status hl-agent exits with when Run returns err.
func ExitStatus(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, agent.ErrReboot):
		return bundle.ExitReboot
	case errors.Is(err, agent.ErrLocked):
		return bundle.ExitLocked
	default:
		return 1
	}
}

// Run runs the command that args, hl-agent's arguments, name. When a host needs
// a reboot, the error wraps agent.ErrReboot.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return usage()
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	state := fs.String("state", "", "state directory, e.g. /userdata/hl")
	root := fs.String("root", "/", "prefix for the files the agent manages, but not for the TPM, snapshot's --out or what the programs it runs change")
	// Only the command that obeys an option takes it: the others refuse it.
	var dryRun bool
	var out string
	var scopes []string
	var container string
	switch cmd {
	case "apply":
		fs.BoolVar(&dryRun, "dry-run", false, "report changes without applying them")
	case "snapshot":
		fs.StringVar(&out, "out", "", "the file to write, replaced whole, instead of stdout")
	case "restart", "stop", "wait":
		fs.Func("scope", "the scope to act on; restart and stop read scopes from stdin without it", func(s string) error {
			scopes = []string{s}
			return nil
		})
	}
	if cmd == "restart" {
		fs.Func("container", "restart only this container of --scope's service, as podman names it, e.g. media-vpn", func(s string) error {
			if s == "" {
				return errors.New("it names no container")
			}
			container = s
			return nil
		})
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	// Parsing stops at the first argument that isn't an option, which would
	// leave the options after it ignored.
	if *state == "" || fs.NArg() > 0 || (container != "" && scopes == nil) {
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
			bundle.Systemd: systemd.Driver{Exec: agent.OS{}.Run, Output: agent.OS{}.Query, LookupUser: agent.OS{}.LookupUser},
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
		if err == nil && out != "" {
			return agent.WriteSnapshot(out, snap)
		}
		return encode(stdout, snap, err)

	case "restart":
		if container != "" {
			return a.RestartContainer(ctx, scopes[0], container)
		}
		if scopes == nil {
			if scopes, err = decode[[]string](stdin, "scopes"); err != nil {
				return err
			}
		}
		return a.Restart(ctx, scopes)

	case "stop":
		if scopes == nil {
			if scopes, err = decode[[]string](stdin, "scopes"); err != nil {
				return err
			}
		}
		return a.Stop(ctx, scopes)

	case "wait":
		if scopes == nil {
			return usage()
		}
		return a.Wait(ctx, scopes[0])

	case "run-stopped":
		r, err := decode[wire.StoppedRun](stdin, "the unit to run")
		if err != nil {
			return err
		}
		return a.RunStopped(ctx, r)

	case "devid":
		return provisionDevID(*root, stdin, stdout)

	case "apply":
		return apply(ctx, a, stdin, stdout, dryRun)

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

// provisionDevID provisions the host's DevID, for x509pop below root or in its
// TPM, as the request on stdin asks.
func provisionDevID(root string, stdin io.Reader, stdout io.Writer) error {
	r, err := decode[devid.Request](stdin, "the DevID request")
	if err != nil {
		return err
	}
	if r.X509Pop {
		c, err := devid.ProvisionX509Pop(filepath.Join(root, devid.X509PopDir), r)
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
