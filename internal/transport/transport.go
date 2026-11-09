// Package transport runs commands on hosts: over SSH, or locally for tests.
package transport

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/kevinburke/ssh_config"
	"github.com/skeema/knownhosts"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Conn runs shell commands on one host.
type Conn interface {
	// Run runs cmd through the host's shell with stdin, writing its output
	// to stdout and stderr.
	Run(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error
	Close() error
}

// Quote quotes s for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SSH is a connection to a host. Sessions share one TCP connection.
type SSH struct {
	client *ssh.Client
}

// Dial connects to host as username, checking the host key against
// ~/.ssh/known_hosts. Like ssh, it takes the SSH agent from IdentityAgent in
// ~/.ssh/config, else from envSock ($SSH_AUTH_SOCK), and an empty username
// from User in ~/.ssh/config, else the local user.
func Dial(ctx context.Context, host, username, envSock string) (*SSH, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	agentSock := agentSocket(home, host, envSock)
	if agentSock == "" {
		return nil, fmt.Errorf("no SSH agent for %s: set IdentityAgent in ~/.ssh/config or SSH_AUTH_SOCK", host)
	}
	if username == "" {
		username = ssh_config.Get(host, "User")
	}
	if username == "" {
		u, err := user.Current()
		if err != nil {
			return nil, err
		}
		username = u.Username
	}
	kh, err := knownhosts.NewDB(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return nil, fmt.Errorf("reading known_hosts: %w", err)
	}

	var d net.Dialer
	agentConn, err := d.DialContext(ctx, "unix", agentSock)
	if err != nil {
		return nil, fmt.Errorf("connecting to the SSH agent: %w", err)
	}
	defer agentConn.Close()

	addr := net.JoinHostPort(host, "22")
	cfg := &ssh.ClientConfig{
		User: username,
		Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(agent.NewClient(agentConn).Signers)},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			err := kh.HostKeyCallback()(hostname, remote, key)
			if knownhosts.IsHostUnknown(err) {
				return fmt.Errorf("%s is not in ~/.ssh/known_hosts: connect once with ssh to add it", host)
			}
			return err
		},
		// Offer only the key types known_hosts has for this host, so the
		// server doesn't pick one that can't be verified.
		HostKeyAlgorithms: kh.HostKeyAlgorithms(addr),
	}

	tcp, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(tcp, addr, cfg)
	if err != nil {
		tcp.Close()
		return nil, fmt.Errorf("ssh %s@%s: %w", username, host, err)
	}
	return &SSH{client: ssh.NewClient(c, chans, reqs)}, nil
}

// Run runs cmd in a new session.
func (s *SSH) Run(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error {
	sess, err := s.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdin, sess.Stdout, sess.Stderr = stdin, stdout, stderr

	done := make(chan error, 1)
	go func() { done <- sess.Run(cmd) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		sess.Close()
		return ctx.Err()
	}
}

// Close closes the connection.
func (s *SSH) Close() error { return s.client.Close() }

// Local runs commands on this machine with sh. Tests use it in place of a
// host.
type Local struct{}

// Run runs cmd with sh -c.
func (Local) Run(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error {
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Stdin, c.Stdout, c.Stderr = stdin, stdout, stderr
	return c.Run()
}

// Close does nothing.
func (Local) Close() error { return nil }

// agentSocket returns the SSH agent socket ssh would use for host.
func agentSocket(home, host, envSock string) string {
	sock := strings.Trim(ssh_config.Get(host, "IdentityAgent"), `"`)
	switch sock {
	case "", "SSH_AUTH_SOCK":
		return envSock
	case "none":
		return ""
	}
	if rest, ok := strings.CutPrefix(sock, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return os.ExpandEnv(sock)
}
