// Package httpserver serves HTTP for the lab's long-running programs, and lets
// the requests in flight finish when they're told to stop.
package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/chainguard-dev/clog"
)

// grace is how long requests in flight have to finish once told to stop.
const grace = 5 * time.Second

// Serve serves ln until ctx is done, over TLS if srv.TLSConfig is set, then
// closes it and returns once the requests in flight have finished or had 5
// seconds to. Running out of time is logged, not returned. An error from
// accepting connections is returned at once. Only ctx may stop srv, and Serve
// sets its ReadHeaderTimeout and BaseContext: requests get ctx's values, such
// as the logger, but not its cancellation.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener) error {
	return serve(ctx, srv, ln, grace)
}

func serve(ctx context.Context, srv *http.Server, ln net.Listener, grace time.Duration) error {
	requests := context.WithoutCancel(ctx)
	srv.ReadHeaderTimeout = 10 * time.Second
	srv.BaseContext = func(net.Listener) context.Context { return requests }

	drained := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		shutdown, cancel := context.WithTimeout(requests, grace)
		defer cancel()
		drained <- srv.Shutdown(shutdown)
	})
	defer stop()

	var err error
	if srv.TLSConfig != nil {
		err = srv.ServeTLS(ln, "", "")
	} else {
		err = srv.Serve(ln)
	}
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// It stops listening as soon as Shutdown starts, not once it's done.
	if err := <-drained; err != nil {
		clog.FromContext(ctx).Warn("stopping with requests still in flight", "error", err)
	}
	return nil
}
