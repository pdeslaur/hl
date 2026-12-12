// Package agentbin embeds the hl-agent binaries hl installs on hosts.
//
// Build them before building hl:
//
//	go generate ./internal/agentbin && go install ./cmd/hl
package agentbin

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"

	"github.com/pdeslaur/hl"
)

//go:generate env CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-arm ../../cmd/hl-agent
//go:generate env CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-arm64 ../../cmd/hl-agent
//go:generate env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/hl-agent-linux-amd64 ../../cmd/hl-agent

//go:embed bin
var bins embed.FS

// Binary is an agent build for one architecture.
type Binary struct {
	Data   []byte
	SHA256 string
}

// For returns the agent built for GOARCH arch on linux.
func For(arch string) (Binary, error) {
	name := "hl-agent-linux-" + arch
	var data []byte
	var err error
	if custom := hl.AgentBins(); custom != nil {
		data, err = fs.ReadFile(custom, "bin/"+name)
		if err != nil {
			data, err = fs.ReadFile(custom, name)
		}
	}
	if len(data) == 0 {
		data, err = bins.ReadFile("bin/" + name)
	}
	if err != nil {
		return Binary{}, fmt.Errorf("no hl-agent for linux/%s in this hl build: run `go generate ./internal/agentbin` and reinstall hl", arch)
	}
	h := sha256.Sum256(data)
	return Binary{Data: data, SHA256: hex.EncodeToString(h[:])}, nil
}
