// Command hlet serves its host's snapshot and live samples to the lab's
// dashboard, and restarts and stops the host's services when an admin asks
// through it, over mTLS with the SVID its unit fetched from the host's SPIRE
// agent before it started, accepting the dashboard's SPIFFE ID alone. It
// reads the SVID once: its unit restarts it before the SVID expires. It runs unprivileged, as the
// hlet system user: to act on a service, it has systemd start the root unit the
// spec allows for it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/sethvargo/go-envconfig/v2"
	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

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
	// Samples is where it saves its samples on stopping and reads them back
	// on starting, if set.
	Samples string `env:"HLET_SAMPLES"`
	// Issuer signs the dashboard's users in, as its client ClientID, and
	// AdminClaims is a JSON object of the claims of the users who may act on
	// services. hl sets the three together: without them, hlet refuses every
	// action.
	Issuer      string `env:"HLET_ISSUER"`
	ClientID    string `env:"HLET_CLIENT_ID"`
	AdminClaims string `env:"HLET_ADMIN_CLAIMS"`
	// SVIDDir holds what spire-agent api fetch x509 -write wrote: svid.0.pem,
	// svid.0.key and bundle.0.pem.
	SVIDDir string `env:"HLET_SVID_DIR, default=/run/hlet-svid"`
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
	var claims map[string]string
	if cfg.AdminClaims != "" {
		if err := json.Unmarshal([]byte(cfg.AdminClaims), &claims); err != nil {
			return fmt.Errorf("reading HLET_ADMIN_CLAIMS: %w", err)
		}
	}
	svid, err := x509svid.Load(filepath.Join(cfg.SVIDDir, "svid.0.pem"), filepath.Join(cfg.SVIDDir, "svid.0.key"))
	if err != nil {
		return err
	}
	bundle, err := x509bundle.Load(dashboard.TrustDomain(), filepath.Join(cfg.SVIDDir, "bundle.0.pem"))
	if err != nil {
		return err
	}

	s := &hlet.Sampler{
		Root:      "/",
		Snapshot:  cfg.Snapshot,
		Link:      cfg.Link,
		Keep:      int(cfg.Window / cfg.Interval),
		LookupUID: hlet.LookupUID,
	}
	if cfg.Samples != "" {
		if err := s.Load(cfg.Samples, time.Now().Add(-cfg.Window)); err != nil {
			clog.FromContext(ctx).Warn("loading the samples kept", "error", err)
		}
	}
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		s.Run(ctx, cfg.Interval)
	}()

	actions := &hlet.Actions{
		Units:    "/etc/systemd/system",
		Issuer:   cfg.Issuer,
		ClientID: cfg.ClientID,
		Claims:   claims,
		Start:    hlet.StartUnit,
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           hlet.Handler(cfg.Snapshot, s, actions),
		TLSConfig:         tlsconfig.MTLSServerConfig(svid, bundle, tlsconfig.AuthorizeID(dashboard)),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(_ net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	clog.FromContext(ctx).Info("serving", "listen", cfg.Listen, "id", svid.ID.String(), "dashboard", dashboard.String())
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-sampled
	if cfg.Samples != "" {
		if err := s.Save(cfg.Samples); err != nil {
			clog.FromContext(ctx).Warn("saving the samples", "error", err)
		}
	}
	return nil
}
