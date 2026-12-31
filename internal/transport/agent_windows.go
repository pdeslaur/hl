package transport

import (
	"context"
	"net"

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
