package lego

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs"
)

func TestCloudflare(t *testing.T) {
	l := &Lego{Home: "/var/lib/lego", Unit: "lego-renew", Domains: []string{"a.example.com"}, Email: "a@example.com"}
	l.DNS = certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Op: "op://Lab/Cloudflare/token"}}, PropagationDelay: "30s"}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	if err := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	files := map[string]bundle.File{}
	for _, f := range b.Files {
		files[f.Path] = f
	}
	env := files["/var/lib/lego/dns.env"]
	if len(env.Parts) != 3 || env.Parts[0].Text != "CLOUDFLARE_DNS_API_TOKEN=" || env.Parts[1].Secret.Ref != "op://Lab/Cloudflare/token" {
		t.Errorf("dns.env = %+v", env.Parts)
	}
	renew := files["/var/lib/lego/renew"].Parts[0].Text
	for _, want := range []string{"--dns cloudflare \\\n", "--dns.propagation-wait 30s \\\n"} {
		if !strings.Contains(renew, want) {
			t.Errorf("renew lacks %q:\n%s", want, renew)
		}
	}
	// A host with a package manager has a CA bundle, which Cloudflare's API
	// chains to: no ISRG roots in its place.
	if strings.Contains(renew, "SSL_CERT_FILE") {
		t.Errorf("renew pins the ISRG roots:\n%s", renew)
	}
	if _, ok := files["/var/lib/lego/isrg-roots.pem"]; ok {
		t.Error("isrg-roots.pem written on a host with a CA bundle")
	}
}

func TestRefused(t *testing.T) {
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	for _, tc := range []struct {
		dns  certs.ACMEDNS
		want string
	}{
		{certs.ACMEDNS{CloudflareSTS: &struct{}{}}, "lego can't act through cloudflare-sts yet"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq"}, PropagationTimeout: "5m"}, "not dns.propagationTimeout"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq", Options: map[string]string{"a": "b"}}}, "by its env alone"},
	} {
		l := &Lego{Home: "/var/lib/lego", Unit: "lego-renew", Domains: []string{"a.example.com"}, DNS: tc.dns}
		err := l.Render(h, modules.NewBuilder(&bundle.Bundle{}, "lego", map[string]string{}))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("dns %+v: err = %v, want %q", tc.dns, err, tc.want)
		}
	}
}
