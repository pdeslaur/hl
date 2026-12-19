//go:build !windows

package transport

import (
	"context"
	"net"
)

// defaultAgent is the SSH agent used when neither ~/.ssh/config nor
// $SSH_AUTH_SOCK names one: none.
const defaultAgent = ""

// dialAgent connects to the SSH agent listening on the Unix socket sock.
func dialAgent(ctx context.Context, sock string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", sock)
}
