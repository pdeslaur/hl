package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/transport"
)

// rebootWait is how long rebootHost waits for a host to come back.
const rebootWait = 10 * time.Minute

// confirm asks question on the terminal. Without a terminal to ask on, the
// answer is no.
func confirm(question string) bool {
	if !stdinIsTerminal() {
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// rebootHost reboots a host and waits until it's back: its SSH answers and
// its kernel reports another boot ID, so the host that answers isn't the one
// still shutting down.
func rebootHost(ctx context.Context, cfg *config, h spec.Host, name string) error {
	conn, err := dialHost(ctx, cfg, h, name)
	if err != nil {
		return err
	}
	before, err := bootID(ctx, conn)
	if err != nil {
		conn.Close()
		return err
	}
	cmd := "systemctl reboot"
	if h.Platform.Sudo {
		cmd = "sudo -n " + cmd
	}
	// The connection may drop before the command returns.
	conn.Run(ctx, cmd, nil, io.Discard, io.Discard)
	conn.Close()

	fmt.Fprintf(os.Stderr, "%s: rebooting, waiting for it to come back\n", name)
	deadline := time.Now().Add(rebootWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
		if id, err := probeBootID(ctx, cfg, h, name); err == nil && id != before {
			fmt.Fprintf(os.Stderr, "%s: back\n", name)
			return nil
		}
	}
	return fmt.Errorf("%s didn't come back within %s", name, rebootWait)
}

// probeBootID connects to a host and reads its boot ID, giving up after a
// few seconds while it's down.
func probeBootID(ctx context.Context, cfg *config, h spec.Host, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := dialHost(ctx, cfg, h, name)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return bootID(ctx, conn)
}

// bootID returns the ID the kernel picked for this boot.
func bootID(ctx context.Context, conn transport.Conn) (string, error) {
	var out bytes.Buffer
	if err := conn.Run(ctx, "cat /proc/sys/kernel/random/boot_id", nil, &out, io.Discard); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// stdinIsTerminal reports whether there is a terminal to ask questions on.
func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
