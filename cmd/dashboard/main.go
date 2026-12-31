// Command dashboard is the lab's dashboard: a card for each service of the
// spec.json hl fills it in with, live from each host's hlet, which it reaches
// over mTLS with the SVID the SPIRE agent's Workload API gives it. It serves
// plain HTTP on localhost, behind its pod's Caddy, which signs users in
// and passes it their ID token, for hlet to act on services for the admins.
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
	"github.com/sethvargo/go-envconfig/v2"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/pdeslaur/hl/internal/dashboard"
)

type config struct {
	// Listen is where it serves, behind the pod's Caddy.
	Listen string `env:"DASHBOARD_LISTEN, default=127.0.0.1:8080"`
	// Spec is the spec.json hl fills it in with.
	Spec string `env:"DASHBOARD_SPEC, default=/etc/dashboard/spec.json"`
	// UserHeader is the header Caddy names the signed-in user in, and LogoutPath
	// where it signs them out. hl sets both when Caddy signs users in.
	UserHeader string `env:"DASHBOARD_USER_HEADER"`
	LogoutPath string `env:"DASHBOARD_LOGOUT_PATH"`
	// TokenHeader is the header Caddy passes the user's ID token in, which hl
	// also sets once the lab names its admins.
	TokenHeader string `env:"DASHBOARD_TOKEN_HEADER"`
	// Timeout bounds each request to an hlet, but not the actions.
	Timeout time.Duration `env:"DASHBOARD_HLET_TIMEOUT, default=3s"`
	// PollInterval is how often the dashboard refreshes host snapshots and stats
	// in the background so page navigation renders from memory.
	PollInterval time.Duration `env:"DASHBOARD_POLL_INTERVAL, default=5s"`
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
		clog.FromContext(ctx).Error("dashboard failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	spec, err := dashboard.LoadSpec(cfg.Spec)
	if err != nil {
		return err
	}
	source, err := workloadapi.NewX509Source(ctx)
	if err != nil {
		return err
	}
	defer source.Close()
	svid, err := source.GetX509SVID()
	if err != nil {
		return err
	}

	hlets := &dashboard.Hlets{
		Spec:        spec,
		SVID:        source,
		Bundle:      source,
		TrustDomain: svid.ID.TrustDomain(),
		Timeout:     cfg.Timeout,
	}
	cache := dashboard.NewCache(hlets, spec.HletHosts(), cfg.PollInterval)
	go cache.Run(ctx)

	s := &dashboard.Server{
		Spec:        spec,
		Reporter:    cache,
		Actor:       hlets,
		Now:         time.Now,
		UserHeader:  cfg.UserHeader,
		LogoutPath:  cfg.LogoutPath,
		TokenHeader: cfg.TokenHeader,
	}
	h, err := s.Handler()
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	clog.FromContext(ctx).Info("serving", "listen", cfg.Listen, "id", svid.ID.String(), "hosts", spec.HletHosts())
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
