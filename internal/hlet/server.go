package hlet

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/chainguard-dev/clog"
)

// Handler serves the host's snapshot, as hl-snapshot.service wrote it, at
// GET /snapshot, and the sampler's samples at GET /stats: only those taken
// after an RFC 3339 time with ?since=. POST /services/{service}/{action} and
// POST /services/{service}/containers/{container}/restart are the only routes
// acting on the host, through actions.
func Handler(snapshot string, s *Sampler, actions *Actions) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /snapshot", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(snapshot)
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "no snapshot yet", http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			clog.FromContext(r.Context()).Error("reading the snapshot", "error", err)
			http.Error(w, "reading the snapshot failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		var since time.Time
		if v := r.URL.Query().Get("since"); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				http.Error(w, "since: "+err.Error(), http.StatusBadRequest)
				return
			}
			since = t
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(s.Stats(since)); err != nil {
			clog.FromContext(r.Context()).Warn("writing stats", "error", err)
		}
	})
	mux.HandleFunc("POST /services/{service}/{action}", actions.service)
	mux.HandleFunc("POST /services/{service}/containers/{container}/restart", actions.container)
	return mux
}
