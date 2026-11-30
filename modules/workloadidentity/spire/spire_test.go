package spire

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func TestAgent(t *testing.T) {
	lab := Lab{TrustDomain: "example.com", Domain: "example.com", Version: "1.16.0"}
	lab.Server.Service, lab.Server.Port = "spire-server", 8081
	lab.Agent.UID, lab.Agent.TrustBundleURL, lab.Agent.AvailabilityTarget = 1990, "https://oidc.example.com/bundle", "24h"
	lab.Agent.SHA256 = map[string]string{"arm64": strings.Repeat("3", 64)}
	devid := &DevID{Certificate: "cert", Public: []byte{1}, Private: []byte{2}}
	host := func(arch string) modules.Host {
		return modules.Host{Name: "pi01", Platform: bundle.Platform{Arch: arch, Init: bundle.Systemd}}
	}

	for _, tc := range []struct {
		name    string
		agent   *Agent
		host    modules.Host
		wantErr string
	}{
		{"the host's release, attesting with its DevID", &Agent{Lab: lab, DevID: devid}, host("arm64"), ""},
		{"no DevID", &Agent{Lab: lab}, host("arm64"), "pi01 sets no identity.devid"},
		{"no release for the host's arch", &Agent{Lab: lab, DevID: devid}, host("amd64"), "identity.agent.sha256 has no amd64 release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{}
			err := tc.agent.Render(tc.host, modules.NewBuilder(b, "spire", map[string]string{}))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			files := map[string]bundle.File{}
			for _, f := range b.Files {
				files[f.Path] = f
			}
			want := bundle.Artifact{
				URL:     "https://github.com/spiffe/spire/releases/download/v1.16.0/spire-1.16.0-linux-arm64-musl.tar.gz",
				SHA256:  strings.Repeat("3", 64),
				Extract: "spire-1.16.0/bin/spire-agent",
			}
			if a := files[Bin].Artifact; a == nil || *a != want {
				t.Errorf("release = %+v, want %+v", a, want)
			}
			conf := files[conf+"/agent.conf"]
			if len(conf.Parts) == 0 || !strings.Contains(conf.Parts[0].Text, `server_address = "spire-server.example.com"`) {
				t.Errorf("agent.conf = %+v, want the server's address from the lab's domain", conf.Parts)
			}
		})
	}
}
