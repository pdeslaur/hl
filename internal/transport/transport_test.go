package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/chainguard-dev/clog"
	"golang.org/x/crypto/ssh"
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
	log := clog.New(slog.NewTextHandler(&out, nil)).With("host", "rasp01:22")
	inner := &signer{}
	s := touchSigner{Signer: inner, log: log}
	if _, err := s.Sign(rand.Reader, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if !inner.signed {
		t.Error("didn't sign with the key")
	}
	if got := out.String(); !strings.Contains(got, "touch your security key") || !strings.Contains(got, "host=rasp01:22") {
		t.Errorf("logged %q, want a message to touch the key for rasp01:22", got)
	}
}
