package spire

import (
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/devid"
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
		{"no DevID", &Agent{Lab: lab}, host("arm64"), "pi01 has no DevID or x509pop certificate"},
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

// TestAgentSELinux checks that the agent's host gets the rules letting
// containers reach the socket if it enforces SELinux, and only then.
func TestAgentSELinux(t *testing.T) {
	lab := Lab{TrustDomain: "example.com", Domain: "example.com", Version: "1.16.0"}
	lab.Agent.SHA256 = map[string]string{"arm64": strings.Repeat("3", 64)}
	agent := &Agent{Lab: lab, DevID: &DevID{Certificate: "cert", Public: []byte{1}, Private: []byte{2}}}

	for _, tc := range []struct {
		lsm  bundle.LSM
		want bool
	}{
		{bundle.SELinux, true},
		{bundle.AppArmor, false},
	} {
		t.Run(string(tc.lsm), func(t *testing.T) {
			b := &bundle.Bundle{}
			h := modules.Host{Name: "pi01", Platform: bundle.Platform{Arch: "arm64", Init: bundle.Systemd, LSM: tc.lsm}}
			if err := agent.Render(h, modules.NewBuilder(b, "spire", map[string]string{})); err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(b.Files, func(f bundle.File) bool { return f.Path == selinuxModule })
			if got := i >= 0; got != tc.want {
				t.Fatalf("policy module rendered = %t, want %t", got, tc.want)
			}
			if !tc.want {
				return
			}
			f := b.Files[i]
			if want := []string{"semodule", "-i", selinuxModule}; !slices.Equal(f.Trigger, want) {
				t.Errorf("trigger = %q, want %q", f.Trigger, want)
			}
			for _, rule := range []string{
				"(allow container_t var_run_t (sock_file (write)))",
				"(allow container_t unconfined_service_t (unix_stream_socket (connectto)))",
			} {
				if len(f.Parts) != 1 || !strings.Contains(f.Parts[0].Text, rule) {
					t.Errorf("the policy module lacks %s", rule)
				}
			}
		})
	}
}

func TestAgentX509Pop(t *testing.T) {
	lab := Lab{TrustDomain: "example.com", Domain: "example.com", Version: "1.16.0"}
	lab.Server.Service, lab.Server.Port = "spire-server", 8081
	lab.Agent.SHA256 = map[string]string{"amd64": strings.Repeat("3", 64)}
	c, err := devid.ProvisionX509Pop(t.TempDir(), devid.Request{CommonName: "srv01", X509Pop: true})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := devid.Fingerprint(c.Certificate)
	if err != nil {
		t.Fatal(err)
	}

	b := &bundle.Bundle{}
	h := modules.Host{Name: "srv01", Platform: bundle.Platform{Arch: "amd64", Init: bundle.Systemd}}
	if err := (&Agent{Lab: lab, X509Pop: string(c.Certificate)}).Render(h, modules.NewBuilder(b, "spire", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range b.Files {
		if len(f.Parts) > 0 {
			files[f.Path] = f.Parts[0].Text
		}
	}
	if files[conf+"/x509pop.pem"] != string(c.Certificate) {
		t.Error("the certificate isn't in x509pop.pem")
	}
	for _, path := range []string{conf + "/devid.pem", conf + "/devid.pub", conf + "/devid.priv"} {
		if _, ok := files[path]; ok {
			t.Errorf("%s rendered for x509pop", path)
		}
	}
	if !strings.Contains(files[conf+"/agent.conf"], `NodeAttestor "x509pop"`) ||
		!strings.Contains(files[conf+"/agent.conf"], `private_key_path = "/run/credentials/spire-agent.service/x509pop.key"`) {
		t.Errorf("agent.conf doesn't attest with x509pop:\n%s", files[conf+"/agent.conf"])
	}
	svc := files["/etc/systemd/system/"+unit]
	if !strings.Contains(svc, "LoadCredential=x509pop.key:"+devid.X509PopKey(fp)+"\n") {
		t.Errorf("the unit doesn't load the key named by the fingerprint:\n%s", svc)
	}
	if strings.Contains(svc, "tpmrm0") || strings.Contains(svc, "SupplementaryGroups=tss") {
		t.Errorf("the unit reaches for a TPM:\n%s", svc)
	}
	for _, p := range b.Packages {
		if p == "tpm-udev" {
			t.Error("x509pop installs tpm-udev")
		}
	}
}

// TestAgentX509PopRefused checks that a certificate hl host devid wouldn't
// have made fails to render, with an error naming the host.
func TestAgentX509PopRefused(t *testing.T) {
	lab := Lab{TrustDomain: "example.com", Domain: "example.com", Version: "1.16.0"}
	lab.Agent.SHA256 = map[string]string{"amd64": strings.Repeat("3", 64)}
	c, err := devid.ProvisionX509Pop(t.TempDir(), devid.Request{CommonName: "srv01", X509Pop: true})
	if err != nil {
		t.Fatal(err)
	}
	h := modules.Host{Name: "srv01", Platform: bundle.Platform{Arch: "amd64", Init: bundle.Systemd}}

	for _, tc := range []struct {
		name, cert, wantErr string
	}{
		{"not PEM", "cert", "not a PEM certificate"},
		{"malformed inside valid PEM", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("cert")})), "x509: malformed certificate"},
		{"extra data", string(c.Certificate) + "extra\n", "the PEM holds more than the certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := (&Agent{Lab: lab, X509Pop: tc.cert}).Render(h, modules.NewBuilder(&bundle.Bundle{}, "spire", map[string]string{}))
			if want := "srv01's x509pop certificate: " + tc.wantErr; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}
