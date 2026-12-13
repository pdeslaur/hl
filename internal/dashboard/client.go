package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

	"github.com/pdeslaur/hl/internal/hlet"
	"github.com/pdeslaur/hl/internal/wire"
)

// Report is what a host's hlet reports, or why it couldn't be reached.
type Report struct {
	Snapshot *wire.Snapshot
	Stats    *hlet.Stats
	Err      error
}

// Reporter fetches each host's report.
type Reporter interface {
	Report(ctx context.Context, host string) Report
}

// Hlets fetches reports from each host's hlet over mTLS, with the
// dashboard's SVID, accepting spiffe://<trust domain>/host/<host>/hlet alone.
// It holds each host's stats, asking only for the samples taken since.
type Hlets struct {
	Spec   *Spec
	SVID   x509svid.Source
	Bundle x509bundle.Source
	// TrustDomain is the dashboard's, and the hlets'.
	TrustDomain spiffeid.TrustDomain
	// Timeout bounds each request.
	Timeout time.Duration

	mu      sync.Mutex
	clients map[string]*http.Client
	stats   map[string]hlet.Stats
}

// Report fetches host's snapshot and the stats sampled since the last
// report's concurrently.
func (h *Hlets) Report(ctx context.Context, host string) Report {
	c, base, err := h.client(host)
	if err != nil {
		return Report{Err: err}
	}
	statsURL := base + "/stats"
	h.mu.Lock()
	if held := h.stats[host].Host; len(held) > 0 {
		statsURL += "?" + url.Values{"since": {held[len(held)-1].Time.Format(time.RFC3339Nano)}}.Encode()
	}
	h.mu.Unlock()
	var (
		snap     wire.Snapshot
		delta    hlet.Stats
		snapErr  error
		statsErr error
		wg       sync.WaitGroup
	)
	wg.Go(func() { snapErr = get(ctx, c, base+"/snapshot", &snap) })
	wg.Go(func() { statsErr = get(ctx, c, statsURL, &delta) })
	wg.Wait()
	if snapErr != nil {
		return Report{Err: snapErr}
	}
	if statsErr != nil {
		return Report{Err: statsErr}
	}
	h.mu.Lock()
	st := h.stats[host].Merge(delta)
	if h.stats == nil {
		h.stats = map[string]hlet.Stats{}
	}
	h.stats[host] = st
	h.mu.Unlock()
	return Report{Snapshot: &snap, Stats: &st}
}

// client returns the client reaching host's hlet, and its base URL.
func (h *Hlets) client(host string) (*http.Client, string, error) {
	sh, ok := h.Spec.Hosts[host]
	if !ok {
		return nil, "", fmt.Errorf("no host %s in the spec", host)
	}
	base := "https://" + net.JoinHostPort(sh.Address, strconv.Itoa(h.Spec.Port))
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.clients[host]; ok {
		return c, base, nil
	}
	id, err := spiffeid.FromSegments(h.TrustDomain, "host", host, "hlet")
	if err != nil {
		return nil, "", err
	}
	c := &http.Client{
		Timeout:   h.Timeout,
		Transport: &http.Transport{TLSClientConfig: tlsconfig.MTLSClientConfig(h.SVID, h.Bundle, tlsconfig.AuthorizeID(id))},
	}
	if h.clients == nil {
		h.clients = map[string]*http.Client{}
	}
	h.clients[host] = c
	return c, base, nil
}

func get(ctx context.Context, c *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// reports fetches every host's report concurrently.
func reports(ctx context.Context, r Reporter, hosts []string) map[string]Report {
	out := make(map[string]Report, len(hosts))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range hosts {
		wg.Go(func() {
			rep := r.Report(ctx, h)
			mu.Lock()
			out[h] = rep
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}
