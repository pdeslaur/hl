package httpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chainguard-dev/clog"
)

// listen returns a listener on a Unix socket, which also works in sandboxes
// that refuse connections over TCP.
func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

// transport connects to ln, whatever the URL's host, and trusts the
// certificates in roots.
func transport(ln net.Listener, roots *x509.CertPool) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, ln.Addr().Network(), ln.Addr().String())
		},
		TLSClientConfig:   &tls.Config{RootCAs: roots},
		DisableKeepAlives: true,
	}
}

func TestServeFinishesRequestsInFlight(t *testing.T) {
	// For its certificate, which is valid for example.com.
	ts := httptest.NewTLSServer(nil)
	defer ts.Close()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())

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
			ln := listen(t)
			client := &http.Client{Transport: transport(ln, roots)}
			served := make(chan error, 1)
			// Longer than the test takes, however slow the machine.
			go func() { served <- serve(ctx, srv, ln, time.Minute) }()

			type answer struct {
				body string
				err  error
			}
			answered := make(chan answer, 1)
			go func() {
				resp, err := client.Get(tt.scheme + "://example.com")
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
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(started)
			<-finish
		}),
	}
	defer srv.Close()
	ln := listen(t)
	client := &http.Client{Transport: transport(ln, nil)}
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, ln, 50*time.Millisecond) }()
	go func() {
		if resp, err := client.Get("http://example.com"); err == nil {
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

func TestServeReturnsListenerErrors(t *testing.T) {
	// A Serve that waited for ctx would return nil once it times out.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ln := listen(t)
	ln.Close()
	if err := Serve(ctx, &http.Server{}, ln); err == nil || ctx.Err() != nil {
		t.Errorf("Serve: %v (context: %v), want the closed listener's error at once", err, ctx.Err())
	}
}
