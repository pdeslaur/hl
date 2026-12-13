package dashboard

import (
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/chainguard-dev/clog"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// Server serves the dashboard: the overview of every host and service at /,
// a service's page at /services/<name>, both fetched live from the hosts'
// hlets, and its static files. Nothing it serves acts on a host.
type Server struct {
	Spec     *Spec
	Reporter Reporter
	// Now returns the time pages are rendered at.
	Now func() time.Time

	tmpl *template.Template
}

// Handler returns the dashboard's handler.
func (s *Server) Handler() (http.Handler, error) {
	funcs := template.FuncMap{
		"bytes":       bytes,
		"sparkline":   sparkline,
		"shortDigest": shortDigest,
		"ago":         func(t time.Time) string { return ago(s.Now(), t) },
		"percent":     formatPercent,
		"celsius":     func(milli int64) string { return strconv.FormatInt(milli/1000, 10) + "°C" },
	}
	t, err := template.New("").Funcs(funcs).ParseFS(templateFiles, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s.tmpl = t
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.overview)
	mux.HandleFunc("GET /services/{name}", s.service)
	return mux, nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	reps := reports(r.Context(), s.Reporter, s.Spec.HletHosts())
	s.render(w, r, "overview.html", map[string]any{"Hosts": hosts(s.Spec, reps)})
}

func (s *Server) service(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	ss, ok := s.Spec.Services[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	rep := s.Reporter.Report(r.Context(), ss.Host)
	v := service(s.Spec, name, rep)
	var hostErr string
	if rep.Err != nil {
		hostErr = rep.Err.Error()
	}
	s.render(w, r, "service.html", map[string]any{"Service": v, "HostErr": hostErr})
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		clog.FromContext(r.Context()).Error("rendering", "page", name, "error", err)
	}
}

// formatPercent formats a share of a core: one decimal below 10%, none above.
func formatPercent(f float64) string {
	switch {
	case f < 1:
		return "<1%"
	case f < 10:
		return strconv.FormatFloat(f, 'f', 1, 64) + "%"
	default:
		return strconv.FormatFloat(f, 'f', 0, 64) + "%"
	}
}
