// Package command runs hl-agent's commands.
package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	return fmt.Errorf("usage: hl-agent manifest|status|restart|stop|run-stopped|devid --state DIR [--root DIR], hl-agent apply --state DIR [--root DIR] [--dry-run] or hl-agent snapshot --state DIR [--root DIR] [--out FILE]")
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
	switch cmd {
	case "apply":
		fs.BoolVar(&dryRun, "dry-run", false, "report changes without applying them")
	case "snapshot":
		fs.StringVar(&out, "out", "", "the file to write, replaced whole, instead of stdout")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	// Parsing stops at the first argument that isn't an option, which would
	// leave the options after it ignored.
	if *state == "" || fs.NArg() > 0 {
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
		var paths []string
		if err := json.NewDecoder(stdin).Decode(&paths); err != nil && err != io.EOF {
			return fmt.Errorf("decoding paths: %w", err)
		}
		obs, err := a.Observe(ctx, paths)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(obs)

	case "status":
		var scopes []string
		if err := json.NewDecoder(stdin).Decode(&scopes); err != nil {
			return fmt.Errorf("decoding scopes: %w", err)
		}
		statuses, err := a.Status(ctx, scopes)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(statuses)

	case "snapshot":
		snap, err := a.Snapshot(ctx, time.Now())
		if err != nil {
			return err
		}
		if out != "" {
			return agent.WriteSnapshot(out, snap)
		}
		return json.NewEncoder(stdout).Encode(snap)

	case "restart":
		var scopes []string
		if err := json.NewDecoder(stdin).Decode(&scopes); err != nil {
			return fmt.Errorf("decoding scopes: %w", err)
		}
		return a.Restart(ctx, scopes)

	case "stop":
		var scopes []string
		if err := json.NewDecoder(stdin).Decode(&scopes); err != nil {
			return fmt.Errorf("decoding scopes: %w", err)
		}
		return a.Stop(ctx, scopes)

	case "run-stopped":
		var r wire.StoppedRun
		if err := json.NewDecoder(stdin).Decode(&r); err != nil {
			return fmt.Errorf("decoding the unit to run: %w", err)
		}
		return a.RunStopped(ctx, r)

	case "devid":
		var r devid.Request
		if err := json.NewDecoder(stdin).Decode(&r); err != nil {
			return fmt.Errorf("decoding the DevID request: %w", err)
		}
		if r.X509Pop {
			c, err := devid.ProvisionX509Pop(filepath.Join(*root, devid.X509PopDir), r)
			if err != nil {
				return err
			}
			return json.NewEncoder(stdout).Encode(c)
		}
		tpm, err := openTPM(tpmDevice)
		if err != nil {
			return fmt.Errorf("opening the TPM: %w", err)
		}
		defer tpm.Close()
		c, err := devid.Provision(tpm, r)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(c)

	case "apply":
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

	default:
		return usage()
	}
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
