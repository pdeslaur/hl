package dashboard

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chainguard-dev/clog"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// Server serves the dashboard: the fleet's overview at /, a host's
// overview at /hosts/<name>, a service's inspector at /services/<name>, all
// fetched live from the hosts' hlets, and its static files. Nothing it serves
// acts on a host.
type Server struct {
	Spec     *Spec
	Reporter Reporter
	// Now returns the time pages are rendered at.
	Now func() time.Time
	// UserHeader is the request header naming the signed-in user, which the
	// proxy in front sets and clients can't; "" when it doesn't sign users in.
	UserHeader string
	// LogoutPath is where the proxy signs the user out.
	LogoutPath string

	tmpl *template.Template
}

// Handler returns the dashboard's handler.
func (s *Server) Handler() (http.Handler, error) {
	funcs := template.FuncMap{
		"bytes":        bytes,
		"cpuSparkline": cpuSparkline,
		"memSparkline": memSparkline,
		"cpuChart":     cpuChart,
		"memChart":     memChart,
		"shortDigest":  shortDigest,
		"ago":          func(t time.Time) string { return ago(s.Now(), t) },
		"uptime":       formatUptime,
		"percent":      formatPercent,
		"load":         func(v float64) string { return fmt.Sprintf("%.2f", v) },
		"psi":          func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
		"barWidth":     func(p float64) string { return fmt.Sprintf("%.0f%%", max(0, min(100, p))) },
		"celsius":      func(milli int64) string { return strconv.FormatInt(milli/1000, 10) + "°C" },
		"stateClass":   func(st State) string { return strings.ReplaceAll(string(st), " ", "-") },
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
	mux.HandleFunc("GET /hosts/{name}", s.host)
	mux.HandleFunc("GET /services/{name}", s.service)
	return mux, nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	reps := reports(r.Context(), s.Reporter, s.Spec.HletHosts())
	data := pageData(s.Spec, reps, s.Now(), "Fleet", "fleet")
	s.render(w, r, "overview.html", data)
}

func (s *Server) host(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !slices.Contains(s.Spec.HletHosts(), name) {
		http.NotFound(w, r)
		return
	}
	reps := reports(r.Context(), s.Reporter, s.Spec.HletHosts())
	data := pageData(s.Spec, reps, s.Now(), name, "host:"+name)
	for i := range data.Hosts {
		if data.Hosts[i].Name == name {
			data.Host = &data.Hosts[i]
			break
		}
	}
	s.render(w, r, "host.html", data)
}

func (s *Server) service(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	ss, ok := s.Spec.Services[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	reps := reports(r.Context(), s.Reporter, s.Spec.HletHosts())
	data := pageData(s.Spec, reps, s.Now(), name, "service:"+name)
	if rep := reps[ss.Host]; rep.Err != nil {
		data.HostErr = rep.Err.Error()
	}
	for i := range data.Hosts {
		if data.Hosts[i].Name != ss.Host {
			continue
		}
		for j := range data.Hosts[i].Services {
			if data.Hosts[i].Services[j].Name == name {
				data.Service = &data.Hosts[i].Services[j]
				break
			}
		}
	}
	s.render(w, r, "service.html", data)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data PageData) {
	if s.UserHeader != "" {
		data.User = r.Header.Get(s.UserHeader)
		data.LogoutPath = s.LogoutPath
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		clog.FromContext(r.Context()).Error("rendering", "page", name, "error", err)
	}
}

// formatPercent formats a share of a core: <1% below 1%, one decimal below 10%,
// none above.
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
