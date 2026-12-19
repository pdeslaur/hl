package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"testing"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh/agent"
)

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

func TestDialAgentPipe(t *testing.T) {
	pipe := fmt.Sprintf(`\\.\pipe\hl-test-agent-%d`, os.Getpid())
	l, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = agent.ServeAgent(keyring, c)
	}()

	conn, err := dialAgent(context.Background(), pipe)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	keys, err := agent.NewClient(conn).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 {
		t.Errorf("got %d keys, want 1", len(keys))
	}
}
