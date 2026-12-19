package transport

import (
	"context"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
)

// defaultAgent is the SSH agent used when neither ~/.ssh/config nor
// %SSH_AUTH_SOCK% names one: the named pipe of Windows' own OpenSSH agent,
// which ssh uses too.
const defaultAgent = `\\.\pipe\openssh-ssh-agent`

// dialAgent connects to the SSH agent at sock: a named pipe, as Windows'
// OpenSSH agent and Pageant offer, or else a Unix socket.
func dialAgent(ctx context.Context, sock string) (net.Conn, error) {
	if isPipe(sock) {
		return winio.DialPipeContext(ctx, sock)
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", sock)
}

// isPipe reports whether path names a named pipe, as \\.\pipe\name, which
// ssh_config also accepts with forward slashes.
func isPipe(path string) bool {
	p := strings.ReplaceAll(path, "/", `\`)
	return len(p) > len(`\\.\pipe\`) && strings.EqualFold(p[:len(`\\.\pipe\`)], `\\.\pipe\`)
}
