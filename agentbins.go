package hl

import (
	"io/fs"
	"sync"
)

var (
	agentBinsMu sync.RWMutex
	agentBinsFS fs.FS
)

// RegisterAgentBins registers an fs.FS containing cross-compiled hl-agent
// binaries (named bin/hl-agent-linux-<arch> or hl-agent-linux-<arch>) for
// custom hl binaries built outside the hl repository.
func RegisterAgentBins(files fs.FS) {
	if files == nil {
		panic("hl.RegisterAgentBins: nil fs.FS")
	}
	agentBinsMu.Lock()
	defer agentBinsMu.Unlock()
	agentBinsFS = files
}

// AgentBins returns the fs.FS registered via RegisterAgentBins, or nil.
func AgentBins() fs.FS {
	agentBinsMu.RLock()
	defer agentBinsMu.RUnlock()
	return agentBinsFS
}
