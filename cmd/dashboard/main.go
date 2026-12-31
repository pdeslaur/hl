// Command dashboard is the lab's dashboard: a card for each service of the
// spec.json hl fills it in with, live from each host's hlet, which it reaches
// over mTLS with the SVID the SPIRE agent's Workload API gives it. It serves
// plain HTTP on localhost, behind its pod's Caddy. With the lab's hlet.auth it
// signs users in with PocketID, authenticating with its JWT-SVID; without it,
// signing them in is up to Caddy.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/sethvargo/go-envconfig/v2"
	"github.com/spiffe/go-spiffe/v2/svid/jwtsvid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/pdeslaur/hl/internal/dashboard"
)

type config struct {
	// Listen is where it serves, behind the pod's Caddy.
	Listen string `env:"DASHBOARD_LISTEN, default=127.0.0.1:8080"`
	// Spec is the spec.json hl fills it in with.
	Spec string `env:"DASHBOARD_SPEC, default=/etc/dashboard/spec.json"`
	// SignInSpec is the spec.json of a dashboard signing its users in, used
	// instead of Spec. An image that doesn't know the variable finds no spec
	// and exits.
	SignInSpec string `env:"DASHBOARD_SIGN_IN_SPEC"`
	// Timeout bounds each request to an hlet.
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

// loadSpec reads the spec, refusing to serve everyone when hl asked for sign-in.
func (c config) loadSpec() (*dashboard.Spec, error) {
	if c.SignInSpec == "" {
		return dashboard.LoadSpec(c.Spec)
	}
	spec, err := dashboard.LoadSpec(c.SignInSpec)
	if err != nil {
		return nil, err
	}
	if spec.Auth == nil {
		return nil, fmt.Errorf("%s has no auth, which DASHBOARD_SIGN_IN_SPEC needs", c.SignInSpec)
	}
	return spec, nil
}

// fetchAssertion returns the dashboard's JWT-SVID for audience, from the
// Workload API.
func fetchAssertion(ctx context.Context, audience string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	svid, err := workloadapi.FetchJWTSVID(ctx, jwtsvid.Params{Audience: audience})
	if err != nil {
		return "", err
	}
	return svid.Marshal(), nil
}

func run(ctx context.Context, cfg config) error {
	spec, err := cfg.loadSpec()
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
		Spec:     spec,
		Reporter: cache,
		Now:      time.Now,
	}
	if spec.Auth != nil {
		s.SignIn = &dashboard.SignIn{
			Auth:      *spec.Auth,
			Assertion: fetchAssertion,
			Client:    &http.Client{Timeout: 10 * time.Second},
			Now:       time.Now,
		}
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
	clog.FromContext(ctx).Info("serving", "listen", cfg.Listen, "id", svid.ID.String(), "signIn", spec.Auth != nil, "hosts", spec.HletHosts())
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
