package compile

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
)

// setAppArmor gives the service rules for an AppArmor profile.
func setAppArmor(t *testing.T, s *spec.Spec, service, profile string) {
	t.Helper()
	var options map[string]any
	if err := json.Unmarshal(s.Services[service], &options); err != nil {
		t.Fatal(err)
	}
	options["apparmor"] = map[string]string{"profile": profile, "local": "deny /secret r,\n"}
	raw, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	s.Services[service] = raw
}

func TestCheckHostAppArmor(t *testing.T) {
	// whoami and media run on pi01, whose own layer uses sbin.dhclient.
	// library runs on pi02, which becomes an AppArmor host when it needs one.
	for _, tt := range []struct {
		name     string
		profiles map[string]string // by service
		wantErr  string
	}{
		{name: "none"},
		{name: "a profile of its own", profiles: map[string]string{"whoami": "app"}},
		{name: "two profiles on one host", profiles: map[string]string{"whoami": "app", "media": "other"}},
		{name: "one profile on two hosts", profiles: map[string]string{"whoami": "app", "library": "app"}},
		{name: "one profile on one host", profiles: map[string]string{"whoami": "app", "media": "app"},
			wantErr: "host pi01: /etc/apparmor.d/local/app is added by both media and whoami"},
		{name: "the host's profile", profiles: map[string]string{"whoami": "sbin.dhclient"},
			wantErr: "host pi01: /etc/apparmor.d/local/sbin.dhclient is added by both the host's own layer and whoami"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := loadSpec(t, filepath.Join("..", "..", "testdata", "lab"))
			for service, profile := range tt.profiles {
				setAppArmor(t, s, service, profile)
			}
			if tt.profiles["library"] != "" {
				pi02 := s.Hosts["pi02"]
				pi02.Platform.LSM = bundle.AppArmor
				s.Hosts["pi02"] = pi02
			}
			for _, h := range s.HostNames() {
				err := CheckHost(s, h)
				if tt.wantErr != "" && h == "pi01" {
					if err == nil || err.Error() != tt.wantErr {
						t.Errorf("CheckHost(%s) = %v, want %s", h, err, tt.wantErr)
					}
				} else if err != nil {
					t.Errorf("CheckHost(%s) = %v", h, err)
				}
			}
			if tt.wantErr != "" {
				return
			}
			for service, profile := range tt.profiles {
				b, err := Service(s, service)
				if err != nil {
					t.Fatal(err)
				}
				if text := fileText(t, b, "/etc/apparmor.d/local/"+profile); !strings.Contains(text, "deny /secret r,") {
					t.Errorf("%s's rules = %q", service, text)
				}
			}
		})
	}
}

// TestCheckHostWorkloads covers workloads, and neighbors that don't compile.
func TestCheckHostWorkloads(t *testing.T) {
	const (
		file  = `{"module": "compiletest.render", "files": ["/etc/render"]}`
		fails = `{"module": "compiletest.render", "fail": "render failed"}`
	)
	for _, tt := range []struct {
		name, service, workload, wantErr string
	}{
		{"service and workload", file, file, "host h: /etc/render is added by both svc and work"},
		{"service that doesn't compile", fails, file, "service svc: render failed"},
		{"workload that doesn't compile", file, fails, "workload work: render failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &spec.Spec{
				Hosts:     map[string]spec.Host{"h": {Services: []string{"svc"}, Workloads: []string{"work"}}},
				Services:  map[string]json.RawMessage{"svc": json.RawMessage(tt.service)},
				Workloads: map[string]json.RawMessage{"work": json.RawMessage(tt.workload)},
			}
			if err := CheckHost(s, "h"); err == nil || err.Error() != tt.wantErr {
				t.Errorf("CheckHost = %v, want %s", err, tt.wantErr)
			}
		})
	}
}
