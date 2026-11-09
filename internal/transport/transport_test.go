package transport

import (
	"bytes"
	"context"
	"strings"
	"testing"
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
