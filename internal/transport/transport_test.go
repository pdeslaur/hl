package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chainguard-dev/clog"
	"github.com/kevinburke/ssh_config"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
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

// TestAgentSocket replaces ssh_config.DefaultUserSettings, which is global, so
// it can't run in parallel with tests that read the SSH configuration.
func TestAgentSocket(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	content := `Host unset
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
`
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	old := ssh_config.DefaultUserSettings
	t.Cleanup(func() { ssh_config.DefaultUserSettings = old })
	ssh_config.DefaultUserSettings = &ssh_config.UserSettings{}
	ssh_config.DefaultUserSettings.ConfigFinder(func() string { return config })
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
