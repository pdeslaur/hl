package compile

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
)

// TestServiceVolumeBackups checks what hl move, backup and restore ask of a
// service: which volumes no backup holds, and whether its bundle backs any up.
func TestServiceVolumeBackups(t *testing.T) {
	s := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
	for _, tt := range []struct {
		service  string
		unbacked []string
		data     bool
	}{
		{"media", nil, true},
		{"tailnet", nil, true},
		{"notes", []string{"caddy"}, false},
		{"whoami", []string{"tailscale"}, false},
	} {
		t.Run(tt.service, func(t *testing.T) {
			got, err := Unbacked(s, tt.service)
			if err != nil || !slices.Equal(got, tt.unbacked) {
				t.Errorf("Unbacked = %v, %v; want %v", got, err, tt.unbacked)
			}
			b, err := Service(s, tt.service)
			if err != nil {
				t.Fatal(err)
			}
			if got := HasBackupData(b); got != tt.data {
				t.Errorf("HasBackupData = %v, want %v", got, tt.data)
			}
		})
	}
}

func TestUsesSPIFFE(t *testing.T) {
	s := loadSpec(t, filepath.Join("..", "..", "examples", "04-identity"))
	for service, want := range map[string]bool{"homepage": true, "whoami": false} {
		if got, err := UsesSPIFFE(s, service); err != nil || got != want {
			t.Errorf("UsesSPIFFE(%s) = %v, %v; want %v", service, got, err, want)
		}
	}
}

func TestServiceWarnings(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{"pi01": {
			Platform: bundle.Platform{Arch: "arm64", StateDir: "/var/lib/hl", Init: bundle.Systemd},
			Services: []string{"svc"},
		}},
		Services: map[string]json.RawMessage{
			"svc":  json.RawMessage(`{"module": "service", "name": "svc", "uid": 2099, "containers": {"app": {"image": "x.io/a", "volumes": {"/data": "data"}}}}`),
			"idle": json.RawMessage(`{"module": "service", "name": "idle", "uid": 2098}`),
		},
	}
	want := []string{"service svc: no backup holds volumes [data]; set backup, or backup: false"}
	if got, err := Warnings(s, []string{"svc"}); err != nil || !slices.Equal(got, want) {
		t.Errorf("Warnings = %q, %v; want %q", got, err, want)
	}
	// Neither an unknown service nor one that no host runs has an answer.
	for _, name := range []string{"nope", "idle"} {
		if _, err := Unbacked(s, name); err == nil {
			t.Errorf("Unbacked(%s) succeeded", name)
		}
		if _, err := UsesSPIFFE(s, name); err == nil {
			t.Errorf("UsesSPIFFE(%s) succeeded", name)
		}
		if _, err := Warnings(s, []string{name}); err == nil {
			t.Errorf("Warnings(%s) succeeded", name)
		}
	}
}
