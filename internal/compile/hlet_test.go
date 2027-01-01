package compile

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	dash "github.com/pdeslaur/hl/internal/dashboard"
)

// TestDashboardListsEveryContainer checks that the dashboard's spec.json
// lists each service's containers as its bundle renders them, the
// sidecars facets add included: what facets export (schema.#Exports
// containers) stays in step with what they render. It reads the file as the
// dashboard does, and checks that the dashboard knows every field.
func TestDashboardListsEveryContainer(t *testing.T) {
	s := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
	dashboard, err := Service(s, "dashboard")
	if err != nil {
		t.Fatal(err)
	}
	spec := dashboardSpec(t, fileText(t, dashboard, "/home/dashboard/.config/spec.json"))
	if spec.Port != 9450 {
		t.Errorf("spec.json's port = %d, want 9450", spec.Port)
	}
	if !spec.Hosts["pi02"].ReadOnly {
		t.Error("spec.json's pi02 isn't read-only")
	}
	if got, want := spec.Services["whoami"].Actions, []string{"restart", "stop"}; !slices.Equal(got, want) {
		t.Errorf("spec.json's actions of whoami = %v, want %v", got, want)
	}
	if got, want := slices.Sorted(maps.Keys(spec.Services)), slices.Sorted(maps.Keys(s.Services)); !slices.Equal(got, want) {
		t.Fatalf("spec.json's services = %v, want %v", got, want)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Services)) {
		t.Run(name, func(t *testing.T) {
			b, err := Service(s, name)
			if err != nil {
				t.Fatal(err)
			}
			want := quadletImages(b)
			got := map[string]string{}
			for c, v := range spec.Services[name].Containers {
				got[c] = v.Image
			}
			if !maps.Equal(got, want) {
				t.Errorf("spec.json's containers = %v, want the bundle's %v", got, want)
			}
		})
	}
}

// TestDashboardSignIn checks that a dashboard behind Caddy's sign-in reads the
// user and their ID token from the headers Caddy sets, signs out where Caddy
// does and knows the lab's admins, and that one without it, whose clients could
// set the headers, reads none.
func TestDashboardSignIn(t *testing.T) {
	b, err := Service(loadSpec(t, filepath.Join("testdata", "sign-in")), "gatus")
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string][]string{
		"/home/gatus/.config/containers/systemd/gatus-app.container": {
			"Environment=DASHBOARD_USER_HEADER=X-Remote-User\n",
			"Environment=DASHBOARD_LOGOUT_PATH=/logout\n",
			"Environment=DASHBOARD_TOKEN_HEADER=X-Id-Token\n",
		},
		"/home/gatus/.config/Caddyfile.proxy": {
			"forward_claim preferred_username X-Remote-User\n",
			"logout_path /logout\n",
			"forward_id_token X-Id-Token\n",
			"scope groups\n",
		},
	} {
		text := fileText(t, b, p)
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q:\n%s", p, w, text)
			}
		}
	}

	// Caddy would run it after sign-in, and remove the headers sign-in sets.
	if text := fileText(t, b, "/home/gatus/.config/Caddyfile.proxy"); strings.Contains(text, "request_header -") {
		t.Errorf("Caddyfile.proxy removes the headers sign-in sets:\n%s", text)
	}

	spec := dashboardSpec(t, fileText(t, b, "/home/gatus/.config/spec.json"))
	if want := map[string]string{"groups": "lab admins"}; !maps.Equal(spec.AdminClaims, want) {
		t.Errorf("spec.json's admin claims = %v, want %v", spec.AdminClaims, want)
	}

	open, err := Service(loadSpec(t, filepath.Join("..", "..", "testdata", "lab")), "dashboard")
	if err != nil {
		t.Fatal(err)
	}
	if q := fileText(t, open, "/home/dashboard/.config/containers/systemd/dashboard-app.container"); strings.Contains(q, "DASHBOARD_USER_HEADER") || strings.Contains(q, "DASHBOARD_TOKEN_HEADER") {
		t.Errorf("a dashboard without sign-in reads a header any client can set:\n%s", q)
	}
}

// TestHletAdmins checks that hlet learns whose requests to accept from the
// lab's hlet.adminClaims and the dashboard's https.auth, and that without them
// it's told nothing, so it refuses every action.
func TestHletAdmins(t *testing.T) {
	const unit = "/etc/systemd/system/hlet.service"
	lab := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
	signIn := loadSpec(t, filepath.Join("testdata", "sign-in"))
	// Rendering a host needs its agent's certificate: the test lab's.
	pi01 := signIn.Hosts["pi01"]
	pi01.Identity = lab.Hosts["pi01"].Identity
	signIn.Hosts["pi01"] = pi01
	b, err := Host(signIn, "pi01")
	if err != nil {
		t.Fatal(err)
	}
	const want = "Environment=HLET_ISSUER=https://id.example.com\n" +
		"Environment=HLET_CLIENT_ID=00000000-0000-4000-8000-000000000007\n" +
		`Environment="HLET_ADMIN_CLAIMS={\"groups\":\"lab admins\"}"` + "\n"
	if text := fileText(t, b, unit); !strings.Contains(text, want) {
		t.Errorf("%s lacks %q:\n%s", unit, want, text)
	}

	b, err = Host(lab, "pi01")
	if err != nil {
		t.Fatal(err)
	}
	if text := fileText(t, b, unit); strings.Contains(text, "HLET_ISSUER") || strings.Contains(text, "HLET_ADMIN_CLAIMS") {
		t.Errorf("hlet accepts admins without the lab's hlet.adminClaims:\n%s", text)
	}
}

// dashboardSpec returns text, a rendered spec.json, as the dashboard loads it.
// LoadSpec ignores a field it doesn't know, so dashboardSpec also decodes text
// strictly, to fail on one.
func dashboardSpec(t *testing.T, text string) *dash.Spec {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(new(dash.Spec)); err != nil {
		t.Fatalf("spec.json doesn't match dashboard.Spec: %v", err)
	}
	p := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, err := dash.LoadSpec(p)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

// quadletImages returns the image of each container quadlet in b, by
// container name.
func quadletImages(b *bundle.Bundle) map[string]string {
	images := map[string]string{}
	for _, f := range b.Files {
		name, ok := strings.CutSuffix(path.Base(f.Path), ".container")
		if !ok {
			continue
		}
		for _, p := range f.Parts {
			for line := range strings.Lines(p.Text) {
				if image, ok := strings.CutPrefix(strings.TrimSpace(line), "Image="); ok {
					images[name] = image
				}
			}
		}
	}
	return images
}

// fileText returns the text of the file at p in b.
func fileText(t *testing.T, b *bundle.Bundle, p string) string {
	t.Helper()
	for _, f := range b.Files {
		if f.Path == p {
			var text strings.Builder
			for _, part := range f.Parts {
				text.WriteString(part.Text)
			}
			return text.String()
		}
	}
	t.Fatalf("no file %s in %s's bundle", p, b.Scope)
	return ""
}
