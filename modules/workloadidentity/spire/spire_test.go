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

// TestAgentDelegate checks that a delegate alone turns on the
// DelegatedIdentity API, and that its directory comes from systemd-tmpfiles:
// a bundle.Dir would drop its setgid bit.
func TestAgentDelegate(t *testing.T) {
	lab := Lab{TrustDomain: "example.com", Domain: "example.com", Version: "1.16.0"}
	lab.Agent.SHA256 = map[string]string{"arm64": strings.Repeat("3", 64)}
	render := func(d *modules.SPIFFEDelegate) (*bundle.Bundle, map[string]bundle.File) {
		t.Helper()
		b := &bundle.Bundle{}
		h := modules.Host{Name: "pi01", Platform: bundle.Platform{Arch: "arm64", Init: bundle.Systemd}}
		a := &Agent{Lab: lab, DevID: &DevID{Certificate: "cert"}, Delegate: d}
		if err := a.Render(h, modules.NewBuilder(b, "spire", map[string]string{})); err != nil {
			t.Fatal(err)
		}
		files := map[string]bundle.File{}
		for _, f := range b.Files {
			files[f.Path] = f
		}
		return b, files
	}
	const service = "/etc/systemd/system/" + unit

	b, files := render(&modules.SPIFFEDelegate{Workload: "broker", GID: 1500})
	for path, want := range map[string]string{
		conf + "/agent.conf": `    admin_socket_path = "/run/spire/admin/api.sock"
    authorized_delegates = ["spiffe://example.com/host/pi01/broker"]
}
`,
		service:       "\nReadWritePaths=/run/spire/admin\n",
		adminTmpfiles: "\nd /run/spire/admin 2750 spire-agent 1500 -\n",
	} {
		if f := files[path]; len(f.Parts) == 0 || !strings.Contains(f.Parts[0].Text, want) {
			t.Errorf("%s = %+v, want it to contain %q", path, f.Parts, want)
		}
	}
	f := files[adminTmpfiles]
	if want := []string{"systemd-tmpfiles", "--create", adminTmpfiles}; !slices.Equal(f.Trigger, want) {
		t.Errorf("trigger = %q, want %q", f.Trigger, want)
	}
	if f.Unit != unit {
		t.Errorf("a new group restarts %q, want %s, for a socket of that group", f.Unit, unit)
	}
	for _, d := range b.Dirs {
		if d.Path == AdminDir {
			t.Errorf("%s is a bundle.Dir", AdminDir)
		}
	}

	_, files = render(nil)
	if _, ok := files[adminTmpfiles]; ok {
		t.Errorf("%s rendered without a delegate", adminTmpfiles)
	}
	for _, path := range []string{conf + "/agent.conf", service} {
		if text := files[path].Parts[0].Text; strings.Contains(text, "admin") || strings.Contains(text, "authorized_delegates") {
			t.Errorf("%s opens the API without a delegate:\n%s", path, text)
		}
	}
}
