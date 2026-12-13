package dashboard

import (
	"context"
	"sync"
	"time"
)

// Cache polls each host's Reporter in the background and serves the latest
// cached Report immediately on page renders so navigation never blocks on
// slow or unreachable hlets.
type Cache struct {
	Upstream Reporter
	Hosts    []string
	Interval time.Duration

	mu      sync.RWMutex
	reports map[string]Report
}

// NewCache creates a background-polling cache over upstream for hosts.
func NewCache(upstream Reporter, hosts []string, interval time.Duration) *Cache {
	return &Cache{
		Upstream: upstream,
		Hosts:    append([]string(nil), hosts...),
		Interval: interval,
		reports:  make(map[string]Report, len(hosts)),
	}
}

// Run refreshes all hosts immediately, then every Interval until ctx is done.
func (c *Cache) Run(ctx context.Context) {
	c.Refresh(ctx)
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Refresh(ctx)
		}
	}
}

// Refresh fetches every host concurrently and updates the cache.
func (c *Cache) Refresh(ctx context.Context) {
	fresh := reports(ctx, c.Upstream, c.Hosts)
	c.mu.Lock()
	for h, rep := range fresh {
		c.reports[h] = rep
	}
	c.mu.Unlock()
}

// Report returns the last cached report for host, falling back to Upstream
// only if no background sample has completed for host yet.
func (c *Cache) Report(ctx context.Context, host string) Report {
	c.mu.RLock()
	rep, ok := c.reports[host]
	c.mu.RUnlock()
	if ok {
		return rep
	}
	rep = c.Upstream.Report(ctx, host)
	c.mu.Lock()
	c.reports[host] = rep
	c.mu.Unlock()
	return rep
}
