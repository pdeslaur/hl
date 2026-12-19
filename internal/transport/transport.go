// Package transport runs commands on hosts: over SSH, or locally for tests.
package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/kevinburke/ssh_config"
	"github.com/skeema/knownhosts"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/pdeslaur/hl/bastions"
	"github.com/pdeslaur/hl/internal/console"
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
// ~/.ssh/known_hosts, through b when it isn't nil. Like ssh, it takes the SSH
// agent from IdentityAgent in ~/.ssh/config, else from envSock
// ($SSH_AUTH_SOCK), and an empty username from User in ~/.ssh/config, else
// the local user.
func Dial(ctx context.Context, host, username, envSock string, b bastions.Bastion) (*SSH, error) {
	if username == "" {
		username = ssh_config.Get(host, "User")
	}
	if username == "" {
		u, err := user.Current()
		if err != nil {
			return nil, err
		}
		username = loginName(u.Username)
	}
	auth, done, err := authenticate(ctx, host, envSock)
	if err != nil {
		return nil, err
	}
	defer done()

	addr := net.JoinHostPort(host, "22")
	conn, err := dial(ctx, addr, b, auth)
	if err != nil {
		return nil, err
	}
	// The handshake ignores ctx: a host shutting down may accept the
	// connection and never answer.
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, auth.Config(username, addr))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh %s@%s: %w", username, host, err)
	}
	conn.SetDeadline(time.Time{})
	return &SSH{client: ssh.NewClient(c, chans, reqs)}, nil
}

// Proxy connects to host's SSH port, through b when it isn't nil, for ssh to
// speak over: hl host ssh-proxy is its ProxyCommand.
func Proxy(ctx context.Context, host, envSock string, b bastions.Bastion) (net.Conn, error) {
	auth, done, err := authenticate(ctx, host, envSock)
	if err != nil {
		return nil, err
	}
	defer done()
	return dial(ctx, net.JoinHostPort(host, "22"), b, auth)
}

func dial(ctx context.Context, addr string, b bastions.Bastion, auth bastions.SSH) (net.Conn, error) {
	if b != nil {
		return b.Dial(ctx, addr, auth)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// authenticate connects to the SSH agent ssh would use for host, and reads
// ~/.ssh/known_hosts. done disconnects from the agent, once every handshake
// using it is over.
func authenticate(ctx context.Context, host, envSock string) (auth bastions.SSH, done func(), err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return auth, nil, err
	}
	agentSock := agentSocket(home, host, envSock)
	if agentSock == "" {
		return auth, nil, fmt.Errorf("no SSH agent for %s: set IdentityAgent in ~/.ssh/config or SSH_AUTH_SOCK", host)
	}
	kh, err := readKnownHosts(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return auth, nil, fmt.Errorf("reading known_hosts: %w", err)
	}

	agentConn, err := dialAgent(ctx, agentSock)
	if err != nil {
		return auth, nil, fmt.Errorf("connecting to the SSH agent: %w", err)
	}
	keys := agent.NewClient(agentConn)
	log := clog.FromContext(ctx)

	auth = bastions.SSH{
		Config: func(user, addr string) *ssh.ClientConfig {
			signers := func() ([]ssh.Signer, error) {
				ss, err := keys.Signers()
				if err != nil {
					return nil, err
				}
				for i, s := range ss {
					if strings.HasPrefix(s.PublicKey().Type(), "sk-") {
						ss[i] = touchSigner{Signer: s, log: log}
					}
				}
				return ss, nil
			}
			return &ssh.ClientConfig{
				User: user,
				Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(signers)},
				HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
					err := kh.HostKeyCallback()(hostname, remote, key)
					if knownhosts.IsHostUnknown(err) {
						return fmt.Errorf("%s is not in ~/.ssh/known_hosts: connect once with ssh to add it", hostname)
					}
					return err
				},
				// Offer only the key types known_hosts has for this host, so the
				// server doesn't pick one that can't be verified.
				HostKeyAlgorithms: kh.HostKeyAlgorithms(addr),
			}
		},
		Keys: keys.List,
		Add:  keys.Add,
	}
	return auth, func() { agentConn.Close() }, nil
}

// loginName returns the name ssh logs in with for the local user named name:
// on Windows, where it's DOMAIN\user, the user.
func loginName(name string) string {
	if _, user, ok := strings.CutLast(name, `\`); ok {
		return user
	}
	return name
}

// readKnownHosts reads a known_hosts file, skipping the lines x/crypto/ssh
// can't parse, such as host key types newer than it: ssh's UpdateHostKeys
// adds every key a host offers, and one unknown type would otherwise fail the
// whole file, as ssh itself doesn't.
func readKnownHosts(path string) (*knownhosts.HostKeyDB, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var kept bytes.Buffer
	for line := range bytes.Lines(data) {
		if _, _, _, _, _, err := ssh.ParseKnownHosts(line); err == nil || err == io.EOF {
			kept.Write(line)
		}
	}
	tmp, err := os.CreateTemp("", "hl-known_hosts")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(kept.Bytes())
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	return knownhosts.NewDB(tmp.Name())
}

// touchSigner is a security key's signer, which says to touch the key before
// each signature, since the agent signs without a word. A server is asked
// whether it accepts a key before anything is signed, so it only says so for
// the key that logs in.
type touchSigner struct {
	ssh.Signer
	log *clog.Logger
}

func (s touchSigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	done := console.Wait(s.log, "🔑 Touch your security key")
	sig, err := s.Signer.Sign(rand, data)
	if err != nil {
		done("❌ Security key didn't sign", err)
	} else {
		done("✅ Security key touched", nil)
	}
	return sig, err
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

// agentSocket returns the SSH agent socket ssh would use for host. hl signs
// through an agent alone, so where ssh uses none, signing with key files
// itself, hl still takes the agent from envSock: ssh then prints its own
// prompt to touch a security key, which it doesn't for the agent's. Without
// envSock, it's defaultAgent, on Windows the OpenSSH agent's named pipe.
func agentSocket(home, host, envSock string) string {
	sock := strings.Trim(ssh_config.Get(host, "IdentityAgent"), `"`)
	switch sock {
	case "", "SSH_AUTH_SOCK", "none":
		if envSock == "" {
			return defaultAgent
		}
		return envSock
	}
	if rest, ok := strings.CutPrefix(sock, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return os.ExpandEnv(sock)
}
