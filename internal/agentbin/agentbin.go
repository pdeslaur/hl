// Package agentbin embeds the binaries hl installs on hosts, hl-agent and
// hlet, gzipped: hl decompresses the one a host needs.
//
// Build them before building hl:
//
//	go generate ./internal/agentbin && go install ./cmd/hl
package agentbin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/pdeslaur/hl"
)

// Each build is gzipped from stdin, so the archive holds no name or time and
// is the same for the same build.
//go:generate sh -c "CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-arm ../../cmd/hl-agent && gzip -9c < bin/hl-agent-linux-arm > bin/hl-agent-linux-arm.gz && rm bin/hl-agent-linux-arm"
//go:generate sh -c "CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-arm64 ../../cmd/hl-agent && gzip -9c < bin/hl-agent-linux-arm64 > bin/hl-agent-linux-arm64.gz && rm bin/hl-agent-linux-arm64"
//go:generate sh -c "CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-amd64 ../../cmd/hl-agent && gzip -9c < bin/hl-agent-linux-amd64 > bin/hl-agent-linux-amd64.gz && rm bin/hl-agent-linux-amd64"
//go:generate sh -c "CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags=-s -o bin/hlet-linux-arm64 ../../cmd/hlet && gzip -9c < bin/hlet-linux-arm64 > bin/hlet-linux-arm64.gz && rm bin/hlet-linux-arm64"
//go:generate sh -c "CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/hlet-linux-amd64 ../../cmd/hlet && gzip -9c < bin/hlet-linux-amd64 > bin/hlet-linux-amd64.gz && rm bin/hlet-linux-amd64"

//go:embed bin
var bins embed.FS

// Binary is an agent build for one architecture, decompressed.
type Binary struct {
	Data []byte
	// SHA256 is the decompressed build's, which names it on hosts.
	SHA256 string
}

// For returns the agent built for GOARCH arch on linux: a custom hl's, which
// hl.RegisterAgentBins registered, or hl's own.
func For(arch string) (Binary, error) {
	name := "hl-agent-linux-" + arch
	var data []byte
	var err error
	if custom := hl.AgentBins(); custom != nil {
		data, err = read(custom, "bin/"+name)
		if errors.Is(err, fs.ErrNotExist) {
			data, err = read(custom, name)
		}
	}
	if len(data) == 0 && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		data, err = read(bins, "bin/"+name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return Binary{}, fmt.Errorf("no hl-agent for linux/%s in this hl build: run `go generate ./internal/agentbin` and reinstall hl", arch)
	}
	if err != nil {
		return Binary{}, fmt.Errorf("hl-agent for linux/%s: %w", arch, err)
	}
	h := sha256.Sum256(data)
	return Binary{Data: data, SHA256: hex.EncodeToString(h[:])}, nil
}

// read returns the file name in fsys, decompressing name.gz if it's there.
func read(fsys fs.FS, name string) ([]byte, error) {
	gz, err := fs.ReadFile(fsys, name+".gz")
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ReadFile(fsys, name)
	}
	if err != nil {
		return nil, err
	}
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("%s.gz: %w", name, err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s.gz: %w", name, err)
	}
	return data, nil
}

// Hlet returns hlet built for GOARCH arch on linux: a custom hl's, which
// hl.RegisterAgentBins registered, or hl's own. Only systemd hosts run hlet:
// it's built for arm64 and amd64.
func Hlet(arch string) ([]byte, error) {
	name := "hlet-linux-" + arch
	var data []byte
	var err error
	if custom := hl.AgentBins(); custom != nil {
		data, err = read(custom, "bin/"+name)
		if errors.Is(err, fs.ErrNotExist) {
			data, err = read(custom, name)
		}
	}
	if len(data) == 0 && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		data, err = read(bins, "bin/"+name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no hlet for linux/%s in this hl build: run `go generate ./internal/agentbin` and reinstall hl", arch)
	}
	if err != nil {
		return nil, fmt.Errorf("hlet for linux/%s: %w", arch, err)
	}
	return data, nil
}
