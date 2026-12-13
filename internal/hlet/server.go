package hlet

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"

	"github.com/chainguard-dev/clog"
)

// Handler serves the host's snapshot, as hl-snapshot.service wrote it, at
// GET /snapshot, and the sampler's samples at GET /stats. Nothing it serves
// acts on the host.
func Handler(snapshot string, s *Sampler) http.Handler {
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
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(s.Stats()); err != nil {
			clog.FromContext(r.Context()).Warn("writing stats", "error", err)
		}
	})
	return mux
}
