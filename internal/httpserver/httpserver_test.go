package httpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
)

// freeAddr returns a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// waitListening waits until something accepts connections on addr.
func waitListening(t *testing.T, addr string) {
	t.Helper()
	for range 500 {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("nothing listens on %s", addr)
}

func TestServeFinishesRequestsInFlight(t *testing.T) {
	// For its certificate, and a client that trusts it.
	ts := httptest.NewTLSServer(nil)
	defer ts.Close()

	for _, tt := range []struct {
		name, scheme string
		tls          *tls.Config
	}{
		{"HTTP", "http", nil},
		{"TLS", "https", &tls.Config{Certificates: ts.TLS.Certificates}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started, finish := make(chan struct{}), make(chan struct{})
			srv := &http.Server{
				Addr:      freeAddr(t),
				TLSConfig: tt.tls,
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(started)
					<-finish
					if err := r.Context().Err(); err != nil {
						t.Errorf("the request's context: %v, want it not canceled", err)
					}
					io.WriteString(w, "done")
				}),
			}
			served := make(chan error, 1)
			// Longer than the test takes, however slow the machine.
			go func() { served <- serve(ctx, srv, time.Minute) }()
			waitListening(t, srv.Addr)

			type answer struct {
				body string
				err  error
			}
			answered := make(chan answer, 1)
			go func() {
				resp, err := ts.Client().Get(tt.scheme + "://" + srv.Addr)
				if err != nil {
					answered <- answer{err: err}
					return
				}
				defer resp.Body.Close()
				b, err := io.ReadAll(resp.Body)
				answered <- answer{string(b), err}
			}()
			select {
			case <-started:
			case a := <-answered:
				t.Fatalf("answered %q, %v before reaching the handler", a.body, a.err)
			}

			cancel()
			select {
			case err := <-served:
				t.Errorf("Serve returned %v with a request in flight", err)
			case <-time.After(100 * time.Millisecond):
			}
			close(finish)
			if a := <-answered; a.err != nil || a.body != "done" {
				t.Errorf("answered %q, %v, want the full response", a.body, a.err)
			}
			if err := <-served; err != nil {
				t.Errorf("Serve: %v", err)
			}
		})
	}
}

func TestServeLogsRunningOutOfTime(t *testing.T) {
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(clog.WithLogger(t.Context(), clog.New(slog.NewTextHandler(&logs, nil))))
	defer cancel()
	started, finish := make(chan struct{}), make(chan struct{})
	defer close(finish)
	srv := &http.Server{
		Addr: freeAddr(t),
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(started)
			<-finish
		}),
	}
	defer srv.Close()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, 50*time.Millisecond) }()
	waitListening(t, srv.Addr)
	go func() {
		if resp, err := http.Get("http://" + srv.Addr); err == nil {
			resp.Body.Close()
		}
	}()
	<-started

	cancel()
	// Not an error, so that hlet goes on to save its samples.
	if err := <-served; err != nil {
		t.Errorf("Serve: %v, want nil", err)
	}
	if !strings.Contains(logs.String(), "requests still in flight") {
		t.Errorf("logged %q, want that it ran out of time", logs.String())
	}
}

func TestServeReturnsListenErrors(t *testing.T) {
	// A Serve that waited for ctx would return nil once it times out.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// No such port, as some sandboxes let two programs listen on the same one.
	if err := Serve(ctx, &http.Server{Addr: "127.0.0.1:65536"}); err == nil || ctx.Err() != nil {
		t.Errorf("Serve: %v (context: %v), want the error from listening at once", err, ctx.Err())
	}
}
