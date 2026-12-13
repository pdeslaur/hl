// Command hlet serves its host's snapshot and live samples to the lab's
// dashboard, over mTLS with the SVID its host's SPIRE agent gives it,
// accepting the dashboard's SPIFFE ID alone. It runs unprivileged, as the
// hlet system user, and acts on nothing.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/sethvargo/go-envconfig"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/pdeslaur/hl/internal/hlet"
)

type config struct {
	// Listen is the address to serve on, such as 192.168.51.24:9450.
	Listen string `env:"HLET_LISTEN, required"`
	// Dashboard is the SPIFFE ID of the dashboard, the only client served.
	Dashboard string `env:"HLET_DASHBOARD, required"`
	// Snapshot is the file hl-snapshot.service writes.
	Snapshot string `env:"HLET_SNAPSHOT, default=/run/hlet/snapshot.json"`
	// Link is the host's network interface, whose counters it samples.
	Link string `env:"HLET_LINK, default=eth0"`
	// Interval is how often it samples, and Window how long it keeps samples.
	Interval time.Duration `env:"HLET_INTERVAL, default=5s"`
	Window   time.Duration `env:"HLET_WINDOW, default=1h"`
	// SPIFFE_ENDPOINT_SOCKET, the SPIRE agent's Workload API, is read by
	// go-spiffe itself.
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx = clog.WithLogger(ctx, clog.New(slog.NewJSONHandler(os.Stderr, nil)))

	var cfg config
	envconfig.MustProcess(ctx, &cfg)
	if err := run(ctx, cfg); err != nil {
		clog.FromContext(ctx).Error("hlet failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	dashboard, err := spiffeid.FromString(cfg.Dashboard)
	if err != nil {
		return err
	}
	source, err := workloadapi.NewX509Source(ctx)
	if err != nil {
		return err
	}
	defer source.Close()

	s := &hlet.Sampler{
		Root:      "/",
		Snapshot:  cfg.Snapshot,
		Link:      cfg.Link,
		Keep:      int(cfg.Window / cfg.Interval),
		LookupUID: hlet.LookupUID,
	}
	go s.Run(ctx, cfg.Interval)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           hlet.Handler(cfg.Snapshot, s),
		TLSConfig:         tlsconfig.MTLSServerConfig(source, source, tlsconfig.AuthorizeID(dashboard)),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(_ net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	clog.FromContext(ctx).Info("serving", "listen", cfg.Listen, "dashboard", dashboard.String())
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
