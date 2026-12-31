package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/kevinburke/ssh_config"
	hostkeys "github.com/skeema/knownhosts"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/pdeslaur/hl/bastions"
)

func TestQuote(t *testing.T) {
	var out bytes.Buffer
	in := `it's "quoted" $HOME`
	if err := (Local{}).Run(context.Background(), "printf %s "+Quote(in), nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != in {
		t.Errorf("got %q, want %q", out.String(), in)
	}
}

func TestLocalStdin(t *testing.T) {
	var out bytes.Buffer
	if err := (Local{}).Run(context.Background(), "cat", strings.NewReader("hello"), &out, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello" {
		t.Errorf("got %q", out.String())
	}
}

// signer records whether it signed.
type signer struct {
	ssh.Signer
	signed bool
}

func (s *signer) Sign(io.Reader, []byte) (*ssh.Signature, error) {
	s.signed = true
	return &ssh.Signature{}, nil
}

func TestTouchSignerSaysToTouch(t *testing.T) {
	var out bytes.Buffer
	log := clog.New(slog.NewTextHandler(&out, nil)).With("host", "node01:22")
	inner := &signer{}
	s := touchSigner{Signer: inner, log: log}
	if _, err := s.Sign(rand.Reader, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if !inner.signed {
		t.Error("didn't sign with the key")
	}
	if got := out.String(); !strings.Contains(got, "Touch your security key") || !strings.Contains(got, "Security key touched") || !strings.Contains(got, "host=node01:22") {
		t.Errorf("logged %q, want messages to touch the key for node01:22, then that it was", got)
	}
}

func TestReadKnownHostsSkipsUnknownKeyTypes(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "known_hosts")
	content := "# a comment\n" +
		"10.0.1.10 ssh-unknown-type AAAAEHNzaC11bmtub3duLXR5cGU=\n" +
		knownhosts.Line([]string{"10.0.1.10:22"}, key) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	kh, err := readKnownHosts(path)
	if err != nil {
		t.Fatalf("got %v, want the unknown key type skipped", err)
	}
	if err := kh.HostKeyCallback()("10.0.1.10:22", &net.TCPAddr{IP: net.ParseIP("10.0.1.10"), Port: 22}, key); err != nil {
		t.Errorf("the ed25519 key isn't trusted: %v", err)
	}
}

func TestReadKnownHostsTrustsMLDSAHybridKeys(t *testing.T) {
	priv, err := ssh.GenerateCompositeKey(ssh.KeyAlgoMLDSA44Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, []byte(knownhosts.Line([]string{"10.0.1.10:22"}, key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kh, err := readKnownHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := kh.HostKeyCallback()("10.0.1.10:22", &net.TCPAddr{IP: net.ParseIP("10.0.1.10"), Port: 22}, key); err != nil {
		t.Errorf("the ML-DSA hybrid key isn't trusted: %v", err)
	}
	if got := kh.HostKeyAlgorithms("10.0.1.10:22"); !slices.Equal(got, []string{ssh.KeyAlgoMLDSA44Ed25519}) {
		t.Errorf("HostKeyAlgorithms = %v, want [%s]", got, ssh.KeyAlgoMLDSA44Ed25519)
	}
}

func TestLoginName(t *testing.T) {
	for name, want := range map[string]string{
		"alice":          "alice",
		`DESKTOP\alice`:  "alice",
		`CORP\sub\alice`: "alice",
	} {
		if got := loginName(name); got != want {
			t.Errorf("loginName(%q) = %q, want %q", name, got, want)
		}
	}
}

// useSSHConfig makes content the SSH configuration for the test. ssh_config
// finds the home folder without $HOME, and caches what it reads, so this
// replaces its settings. They're global: the test can't run in parallel with
// others that read the SSH configuration.
func useSSHConfig(t *testing.T, content string) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	old := ssh_config.DefaultUserSettings
	t.Cleanup(func() { ssh_config.DefaultUserSettings = old })
	ssh_config.DefaultUserSettings = &ssh_config.UserSettings{}
	ssh_config.DefaultUserSettings.ConfigFinder(func() string { return config })
}

func TestAgentSocket(t *testing.T) {
	useSSHConfig(t, `Host unset
  User alice
Host env
  IdentityAgent SSH_AUTH_SOCK
Host none
  IdentityAgent none
Host home
  IdentityAgent ~/agent.sock
Host quoted
  IdentityAgent "/run/quoted agent.sock"
Host variable
  IdentityAgent ${HL_TEST_AGENT_DIR}/agent.sock
`)
	t.Setenv("HL_TEST_AGENT_DIR", "/run/expanded")

	home := t.TempDir()
	const envSock = "/run/env.sock"
	for _, tt := range []struct {
		name, host, envSock, want string
	}{
		{"not set", "unset", envSock, envSock},
		{"SSH_AUTH_SOCK", "env", envSock, envSock},
		// Unlike ssh, which then uses no agent.
		{"none", "none", envSock, envSock},
		{"not set, without envSock", "unset", "", defaultAgent},
		{"under the home folder", "home", envSock, filepath.Join(home, "agent.sock")},
		{"quoted", "quoted", envSock, "/run/quoted agent.sock"},
		{"with a variable", "variable", envSock, "/run/expanded/agent.sock"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := agentSocket(home, tt.host, tt.envSock); got != tt.want {
				t.Errorf("agentSocket(%q, %q, %q) = %q, want %q", home, tt.host, tt.envSock, got, tt.want)
			}
		})
	}
}

// testHost is the host the tests connect to. No packet reaches it: listener
// takes the connection to a server in the test instead.
const testHost = "10.0.1.10"

// listener is a bastion that connects to itself, whatever the address.
type listener struct{ net.Listener }

func (l listener) Dial(ctx context.Context, _ string, _ bastions.SSH) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", l.Addr().String())
	if err != nil {
		return nil, err
	}
	return hostConn{conn}, nil
}

// hostConn is a connection over a Unix socket that says it's to testHost, as
// checking known_hosts takes a TCP address.
type hostConn struct{ net.Conn }

func (hostConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP(testHost), Port: 22}
}

// listen returns a listener that nothing accepts connections from yet: the
// kernel establishes them, but they get no answer.
func listen(t *testing.T) listener {
	t.Helper()
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "host"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return listener{l}
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setupSSH gives the test its own home folder, with knownHosts as its
// known_hosts, an empty SSH configuration and an SSH agent holding one key. It
// returns the agent's socket and public key.
func setupSSH(t *testing.T, knownHosts string) (envSock string, key ssh.PublicKey) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home folder on Windows
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownHosts), 0o600); err != nil {
		t.Fatal(err)
	}

	useSSHConfig(t, "")

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	key, err = ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	envSock = filepath.Join(home, "agent")
	l, err := net.Listen("unix", envSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = agent.ServeAgent(keyring, c)
			}()
		}
	}()
	return envSock, key
}

// serveSSH answers l's first connection as an SSH server with hostKey, which
// lets clientKey log in. It answers a command with "ran " and the command,
// except hang, which never ends. It closes the returned channel when it
// receives hang, which it can only once.
func serveSSH(t *testing.T, l listener, hostKey ssh.Signer, clientKey ssh.PublicKey) <-chan struct{} {
	t.Helper()
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(key.Marshal(), clientKey.Marshal()) {
				return nil, errors.New("unknown key")
			}
			return nil, nil
		},
	}
	config.AddHostKey(hostKey)
	hanging := make(chan struct{})
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, chans, reqs, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for c := range chans {
			ch, reqs, err := c.Accept()
			if err != nil {
				return
			}
			go func() {
				for req := range reqs {
					var exec struct{ Command string }
					if req.Type != "exec" || ssh.Unmarshal(req.Payload, &exec) != nil {
						_ = req.Reply(false, nil)
						continue
					}
					_ = req.Reply(true, nil)
					if exec.Command == "hang" {
						close(hanging)
						continue
					}
					_, _ = io.WriteString(ch, "ran "+exec.Command)
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					ch.Close()
				}
			}()
		}
	}()
	return hanging
}

// wait returns what f does, failing the test if it takes too long.
func wait(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s didn't return", what)
		return nil
	}
}

func TestRunAfterDeadline(t *testing.T) {
	hostKey := newSigner(t)
	envSock, clientKey := setupSSH(t, knownhosts.Line([]string{testHost}, hostKey.PublicKey()))
	l := listen(t)
	serveSSH(t, l, hostKey, clientKey)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	conn, err := Dial(ctx, testHost, "root", envSock, l)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	run := func(cmd string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		err := wait(t, "Run", func() error {
			return conn.Run(t.Context(), cmd, nil, &stdout, &stderr)
		})
		if err != nil {
			t.Fatalf("running %q: %v", cmd, err)
		}
		if got, want := stdout.String(), "ran "+cmd; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	run("before")
	<-ctx.Done()
	run("after")
}

func TestDialUnknownHost(t *testing.T) {
	hostKey := newSigner(t)
	envSock, clientKey := setupSSH(t, knownhosts.Line([]string{"10.0.1.11"}, hostKey.PublicKey()))
	l := listen(t)
	serveSSH(t, l, hostKey, clientKey)

	conn, err := Dial(t.Context(), testHost, "root", envSock, l)
	if err == nil {
		conn.Close()
		t.Fatal("connected to a host that isn't in known_hosts")
	}
	if !strings.Contains(err.Error(), "connect once with ssh to add it") {
		t.Errorf("got %v, want it to say to connect once with ssh", err)
	}
}

func TestDialChangedHostKey(t *testing.T) {
	envSock, clientKey := setupSSH(t, knownhosts.Line([]string{testHost}, newSigner(t).PublicKey()))
	l := listen(t)
	serveSSH(t, l, newSigner(t), clientKey)

	conn, err := Dial(t.Context(), testHost, "root", envSock, l)
	if err == nil {
		conn.Close()
		t.Fatal("connected to a host whose key differs from the one in known_hosts")
	}
	if !hostkeys.IsHostKeyChanged(err) {
		t.Errorf("got %v, want the host key to have changed", err)
	}
}

func TestDialSilentHost(t *testing.T) {
	envSock, _ := setupSSH(t, "")
	l := listen(t)

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	err := wait(t, "Dial", func() error {
		conn, err := Dial(ctx, testHost, "root", envSock, l)
		if err == nil {
			conn.Close()
		}
		return err
	})
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("got %v, want the handshake to time out", err)
	}
}

func TestRunCancelled(t *testing.T) {
	hostKey := newSigner(t)
	envSock, clientKey := setupSSH(t, knownhosts.Line([]string{testHost}, hostKey.PublicKey()))
	l := listen(t)
	hanging := serveSSH(t, l, hostKey, clientKey)
	conn, err := Dial(t.Context(), testHost, "root", envSock, l)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-hanging
		cancel()
	}()
	err = wait(t, "Run", func() error {
		return conn.Run(ctx, "hang", nil, io.Discard, io.Discard)
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want %v", err, context.Canceled)
	}
}

func TestIsPipe(t *testing.T) {
	for path, want := range map[string]bool{
		`\\.\pipe\openssh-ssh-agent`: true,
		`//./pipe/openssh-ssh-agent`: true,
		`\\.\PIPE\pageant.user.sha`:  true,
		`\\.\pipe\`:                  false,
		`C:\Users\me\agent.sock`:     false,
		"":                           false,
	} {
		if got := isPipe(path); got != want {
			t.Errorf("isPipe(%q) = %v, want %v", path, got, want)
		}
	}
}
