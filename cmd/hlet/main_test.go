package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

	"github.com/pdeslaur/hl/internal/hlet"
	"github.com/pdeslaur/hl/internal/svidtest"
)

// hlet answers the dashboard alone, and saves its samples once told to stop.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	ca := svidtest.NewCA(t)
	dashboard, own := ca.SVID(t, "/dashboard"), ca.SVID(t, "/host/pi01/hlet")
	writeSVID(t, dir, ca, own)
	// A Unix socket also works in sandboxes that refuse connections over TCP.
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	cfg := config{
		Dashboard: dashboard.ID.String(),
		Snapshot:  filepath.Join(dir, "snapshot.json"),
		Interval:  5 * time.Second,
		Window:    time.Hour,
		Samples:   filepath.Join(dir, "samples.json"),
		SVIDDir:   dir,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, cfg, ln) }()

	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", ln.Addr().String())
	}
	authorize := tlsconfig.AuthorizeID(own.ID)
	client := &http.Client{
		Transport: &http.Transport{
			DialContext:       dial,
			TLSClientConfig:   tlsconfig.MTLSClientConfig(dashboard, ca.Bundle(), authorize),
			DisableKeepAlives: true,
		},
		Timeout: 10 * time.Second,
	}
	resp, err := client.Get("https://pi01/stats")
	if err != nil {
		t.Fatalf("the dashboard's request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the dashboard got %s, want 200", resp.Status)
	}

	// The client only learns that its certificate is refused when it reads, as
	// its side of a TLS 1.3 handshake ends first. Sending a request could fail
	// on the closed connection before that.
	conn, err := dial(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	other := tls.Client(conn, tlsconfig.MTLSClientConfig(ca.SVID(t, "/host/pi02/hlet"), ca.Bundle(), authorize))
	if _, err := other.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "bad certificate") {
		t.Errorf("another host's hlet got %v, want its certificate refused", err)
	}

	cancel()
	if err := <-stopped; err != nil {
		t.Errorf("run: %v", err)
	}
	b, err := os.ReadFile(cfg.Samples)
	if err != nil {
		t.Fatalf("the samples weren't saved: %v", err)
	}
	var saved hlet.Stats
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Host) == 0 {
		t.Errorf("saved %s, want a host sample", b)
	}
}

// writeSVID writes svid and ca's bundle to dir, as spire-agent does.
func writeSVID(t *testing.T, dir string, ca *svidtest.CA, svid *x509svid.SVID) {
	t.Helper()
	certs, key, err := svid.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ca.Bundle().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"svid.0.pem": certs, "svid.0.key": key, "bundle.0.pem": bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
