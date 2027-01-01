package lego

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/modules/moduletest"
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
	if len(env.Parts) != 3 || env.Parts[0].Text != "CLOUDFLARE_DNS_API_TOKEN=" || env.Parts[1].Secret.Ref != "op://Lab/Cloudflare/token" || !env.Parts[1].Secret.Dotenv {
		t.Errorf("dns.env = %+v", env.Parts)
	}
	renew := files["/var/lib/lego/renew"].Parts[0].Text
	for _, want := range []string{"--dns 'cloudflare' \\\n", "--dns.propagation-wait '30s' \\\n"} {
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

// TestGeneric checks that text is quoted for lego's parser, and that secrets
// are marked to be once they're resolved.
func TestGeneric(t *testing.T) {
	l := &Lego{Home: "/var/lib/lego", Unit: "lego-renew", Domains: []string{"a.example.com"}, Email: "a@example.com"}
	l.DNS = certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq", Env: map[string]certs.EnvValue{
		"HTTPREQ_ENDPOINT": {Text: "https://dns.example.com"},
		"HTTPREQ_PASSWORD": {Env: "KEY", HMAC: "pi01"},
		"HTTPREQ_USERNAME": {Text: "pa #$s"},
	}}}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	if err := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(b.Files, func(f bundle.File) bool { return f.Path == "/var/lib/lego/dns.env" })
	if i < 0 {
		t.Fatal("no dns.env")
	}
	env := b.Files[i]
	want := "HTTPREQ_ENDPOINT=https://dns.example.com\nHTTPREQ_PASSWORD=REDACTED\nHTTPREQ_USERNAME='pa #$s'\n"
	if got := env.Redacted(); got != want {
		t.Errorf("dns.env = %q, want %q", got, want)
	}
	for _, p := range env.Parts {
		if p.Secret != nil && (!p.Secret.Dotenv || p.Secret.HMAC != "pi01") {
			t.Errorf("secret = %+v, want it derived and quoted", p.Secret)
		}
	}
}

// TestRefused checks that the DNS settings lego can't work with are refused
// before anything is added to the bundle.
func TestRefused(t *testing.T) {
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	for _, tc := range []struct {
		dns  certs.ACMEDNS
		want string
	}{
		{certs.ACMEDNS{CloudflareSTS: &struct{}{}}, "lego can't act through cloudflare-sts yet"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq"}, PropagationTimeout: "5m"}, "not dns.propagationTimeout"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq", Options: map[string]string{"a": "b"}}}, "by its env alone"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq", Env: map[string]certs.EnvValue{"A": {Text: "b\nC=d"}}}}, "dns.generic.env.A: the value holds a line break"},
		{certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq"}, PropagationDelay: "soon"}, "lego's dns.propagationDelay"},
		{certs.ACMEDNS{}, "through cloudflare or a generic provider"},
	} {
		l := &Lego{Home: "/var/lib/lego", Unit: "lego-renew", Domains: []string{"a.example.com"}, Email: "a@example.com", DNS: tc.dns}
		b := &bundle.Bundle{}
		err := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{}))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("dns %+v: err = %v, want %q", tc.dns, err, tc.want)
		}
		if len(b.Users)+len(b.Dirs)+len(b.Files)+len(b.Units) > 0 {
			t.Errorf("dns %+v: Render added to the bundle before refusing", tc.dns)
		}
	}
}

// TestValues checks that #Lego and Render accept the same values in the
// settings that root scripts and systemd units hold, and that both name the
// setting they refuse.
func TestValues(t *testing.T) {
	def := moduletest.Definition(t, ".", "#Lego")
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	paths := []string{"/data", "/var/lib/lego", "/opt/a..b/.hook_1-x"}
	badPaths := []string{"relative", "/", "/data/", "//data", "/a//b", "/var/lib/x/../lego", "/a/./b", "/..", "/a b", "/a;id", "/$(id)", "/a'b", "/a\nb", "/a\n"}
	for _, tc := range []struct {
		setting  string
		set      func(l *Lego, v string)
		accepted []string
		refused  []string
	}{
		{"home", func(l *Lego, v string) { l.Home = v }, paths, append(slices.Clone(badPaths), "")},
		{"deployHook", func(l *Lego, v string) { l.DeployHook = v }, paths, badPaths},
		{"domains", func(l *Lego, v string) { l.Domains = []string{"a.example.com", v} },
			[]string{"example.com", "*.example.com", "a-b.xn--bcher-kva.example", "localhost"},
			[]string{"", "Example.com", "a..com", "example.com.", ".example.com", "-a.com", "a-.com", "a.*.com", "a b.com", "a;id", "a.com\nExecStart=/x", "a.com\n"}},
		{"email", func(l *Lego, v string) { l.Email = v },
			[]string{"a@example.com", "a+b@example.com", "First.Last_1%x@mail.example.com"},
			[]string{"", "a", "@example.com", "a@", "-a@example.com", "a;id@example.com", "a b@example.com", "$x@example.com", "a'b@example.com", "a@example.com\n"}},
		{"resolvers", func(l *Lego, v string) { l.DNS.Resolvers = []string{"1.1.1.1", v} },
			[]string{"1.1.1.1:53", "dns.example.com:53", "::1", "2606:4700:4700::1111", "[2606:4700:4700::1111]:53"},
			[]string{"", "-x", "1.1.1.1 8.8.8.8", "1.1.1.1 {", "1.1.1.1}", "1.1.1.1\n}", "1.1.1.1;id", "1.1.1.1\n"}},
	} {
		check := func(v string, accept bool) {
			l := &Lego{Home: "/var/lib/lego", Unit: "lego-renew", Domains: []string{"a.example.com"}, Email: "a@example.com",
				DNS: certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "TOKEN"}}}}
			tc.set(l, v)

			// Only the settings under test: the others are left unset, as a zero
			// value such as an empty release is not one a spec could hold.
			options := map[string]any{"home": l.Home, "domains": l.Domains, "email": l.Email}
			if l.DeployHook != "" {
				options["deployHook"] = l.DeployHook
			}
			if l.DNS.Resolvers != nil {
				options["dns"] = map[string]any{"cloudflare": map[string]any{"token": map[string]string{"env": "TOKEN"}}, "resolvers": l.DNS.Resolvers}
			}
			data, err := json.Marshal(options)
			if err != nil {
				t.Fatal(err)
			}
			var cueErr error
			if err := def.Unify(cuecontext.New().CompileBytes(data)).Validate(); err != nil {
				cueErr = errors.New(cueerrors.Details(err, nil)) // as hl check prints it
			}

			b := &bundle.Bundle{}
			goErr := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{}))
			for by, err := range map[string]error{"#Lego": cueErr, "Render": goErr} {
				if accept && err != nil {
					t.Errorf("%s refuses %s %q: %v", by, tc.setting, v, err)
				}
				if !accept && (err == nil || !strings.Contains(err.Error(), tc.setting)) {
					t.Errorf("%s with %s %q: err = %v, want one naming the setting", by, tc.setting, v, err)
				}
			}
			if !accept && len(b.Dirs)+len(b.Files)+len(b.Units) > 0 {
				t.Errorf("Render added to the bundle before refusing %s %q", tc.setting, v)
			}
		}
		for _, v := range tc.accepted {
			check(v, true)
		}
		for _, v := range tc.refused {
			check(v, false)
		}
	}
}

// TestQuoted checks that the scripts quote the settings they hold.
func TestQuoted(t *testing.T) {
	l := &Lego{Home: "/data/lego", InitScript: "S99lego-renew", Domains: []string{"example.com", "*.example.com"}, Email: "a+b@example.com", DeployHook: "/data/hook",
		DNS: certs.ACMEDNS{Cloudflare: &certs.Cloudflare{Token: modules.Secret{Env: "TOKEN"}}, Resolvers: []string{"[::1]:53"}}}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "console", Platform: bundle.Platform{Init: bundle.InitD}}
	if err := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range b.Files {
		if len(f.Parts) > 0 {
			files[f.Path] = f.Parts[0].Text
		}
	}
	for path, wants := range map[string][]string{
		"/data/lego/renew": {"SSL_CERT_FILE='/data/lego/isrg-roots.pem'\n", "exec '/data/lego/bin/lego' run", "--path '/data/lego/data' ", "--env-file '/data/lego/dns.env' ",
			"--email 'a+b@example.com' ", "--dns.resolvers '[::1]:53' ", "--domains 'example.com' --domains '*.example.com' ", "--deploy-hook '/data/hook'"},
		"/data/lego/renew-loop":              {"'/data/lego/renew' > '/data/lego/renew.log' "},
		bundle.InitDDir + "/" + l.InitScript: {"nohup '/data/lego/renew-loop' "},
	} {
		for _, want := range wants {
			if !strings.Contains(files[path], want) {
				t.Errorf("%s lacks %q:\n%s", path, want, files[path])
			}
		}
	}
}

// renderInitD renders an instance for a BusyBox init host.
func renderInitD(t *testing.T, home, initScript string) *bundle.Bundle {
	t.Helper()
	l := &Lego{Home: home, InitScript: initScript, Domains: []string{"a.example.com"}, Email: "a@example.com"}
	l.DNS = certs.ACMEDNS{Generic: &certs.Generic{Provider: "httpreq"}}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "console", Platform: bundle.Platform{Init: bundle.InitD}}
	if err := l.Render(h, modules.NewBuilder(b, "lego", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInitDHomePrivate(t *testing.T) {
	b := renderInitD(t, "/userdata/lego", "S99lego-renew")
	want := bundle.Dir{Path: "/userdata/lego", Owner: modules.RootOwner, Mode: 0o700}
	if !slices.Contains(b.Dirs, want) {
		t.Errorf("dirs = %+v, want %+v", b.Dirs, want)
	}
}

// renderSystemd renders l, at /var/lib/lego unless it sets its home, for a
// systemd host.
func renderSystemd(l *Lego) (*bundle.Bundle, error) {
	if l.Home == "" {
		l.Home = "/var/lib/lego"
	}
	if l.Unit == "" {
		l.Unit = "lego-renew"
	}
	l.UID, l.Email = 1992, "a@example.com"
	if l.Domains == nil {
		l.Domains = []string{"a.example.com"}
	}
	l.DNS.Generic = &certs.Generic{Provider: "httpreq"}
	b := &bundle.Bundle{}
	h := modules.Host{Name: "pi01", Platform: bundle.Platform{Init: bundle.Systemd, Packages: bundle.Apt}}
	return b, l.Render(h, modules.NewBuilder(b, "lego", map[string]string{}))
}

// file returns the bundle's file at path.
func file(t *testing.T, b *bundle.Bundle, path string) bundle.File {
	t.Helper()
	i := slices.IndexFunc(b.Files, func(f bundle.File) bool { return f.Path == path })
	if i < 0 {
		t.Fatalf("no %s", path)
	}
	return b.Files[i]
}

// TestSystemdConfined checks that a renewal without a deploy hook runs as its
// own user, which writes only to the data folder, and that one with a hook
// runs as root. Both have a time limit and a private folder.
func TestSystemdConfined(t *testing.T) {
	const group = "root:lego-renew"
	sandbox := []string{"User=lego-renew\n", "Group=lego-renew\n", "ExecStartPre=+chown -hR -P lego-renew:lego-renew /var/lib/lego/data\n",
		"ReadWritePaths=/var/lib/lego/data\n", "InaccessiblePaths=/dev/shm\n", "ProtectSystem=strict\n", "ProtectHome=yes\n", "CapabilityBoundingSet=\n", "NoNewPrivileges=yes\n"}
	for _, tc := range []struct {
		name, hook string
		users      []bundle.User
		dirs       []bundle.Dir
		envOwner   string
		envMode    bundle.Mode
	}{
		{"no hook", "",
			[]bundle.User{{Name: "lego-renew", UID: 1992, GID: 1992, Home: "/var/lib/lego/data", Shell: "/usr/sbin/nologin"}},
			[]bundle.Dir{{Path: "/var/lib/lego", Owner: group, Mode: 0o750}, {Path: "/var/lib/lego/bin", Owner: group, Mode: 0o750},
				{Path: "/var/lib/lego/data", Owner: "lego-renew:lego-renew", Mode: 0o700}},
			group, 0o640},
		{"hook", "/opt/hook", nil,
			[]bundle.Dir{{Path: "/var/lib/lego", Owner: modules.RootOwner, Mode: 0o700}, {Path: "/var/lib/lego/bin", Owner: modules.RootOwner, Mode: 0o700},
				{Path: "/var/lib/lego/data", Owner: modules.RootOwner, Mode: 0o700}},
			modules.RootOwner, 0o600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := renderSystemd(&Lego{DeployHook: tc.hook})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(b.Users, tc.users) {
				t.Errorf("users = %+v, want %+v", b.Users, tc.users)
			}
			if !slices.Equal(b.Dirs, tc.dirs) {
				t.Errorf("dirs = %+v, want %+v", b.Dirs, tc.dirs)
			}
			if env := file(t, b, "/var/lib/lego/dns.env"); env.Owner != tc.envOwner || env.Mode != tc.envMode {
				t.Errorf("dns.env is %s %s, want %s %s", env.Mode, env.Owner, tc.envMode, tc.envOwner)
			}
			unit := file(t, b, "/etc/systemd/system/lego-renew.service").Parts[0].Text
			if !strings.Contains(unit, "TimeoutStartSec=3600\n") {
				t.Errorf("the unit has no time limit:\n%s", unit)
			}
			for _, line := range sandbox {
				if got, want := strings.Contains(unit, line), tc.hook == ""; got != want {
					t.Errorf("the unit has %q: %t, want %t:\n%s", line, got, want, unit)
				}
			}
		})
	}
}

func TestSystemdTimeout(t *testing.T) {
	b, err := renderSystemd(&Lego{Domains: []string{"a.example.com", "b.example.com"}, DNS: certs.ACMEDNS{PropagationDelay: "10m"}})
	if err != nil {
		t.Fatal(err)
	}
	if unit := file(t, b, "/etc/systemd/system/lego-renew.service").Parts[0].Text; !strings.Contains(unit, "TimeoutStartSec=4800\n") {
		t.Errorf("the unit doesn't wait an hour and 10 minutes per domain:\n%s", unit)
	}
}

// TestSandboxRefused checks the settings refused only when the renewal is
// sandboxed.
func TestSandboxRefused(t *testing.T) {
	for _, tc := range []struct{ home, unit, want string }{
		{"/home/lego", "", "lego's home"},
		{"/home", "", "lego's home"},
		{"/root/lego", "", "lego's home"},
		{"/run/user/lego", "", "lego's home"},
		{"/tmp/lego", "", "lego's home"},
		{"/var/tmp/lego", "", "lego's home"},
		{"/homes/lego", "", ""},
		{"", "1lego", "lego's unit"},
		{"", strings.Repeat("a", 33), "lego's unit"},
		{"", strings.Repeat("a", 32), ""},
	} {
		b, err := renderSystemd(&Lego{Home: tc.home, Unit: tc.unit})
		if tc.want == "" {
			if err != nil {
				t.Errorf("home %q, unit %q: %v", tc.home, tc.unit, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("home %q, unit %q: err = %v, want %q", tc.home, tc.unit, err, tc.want)
		}
		if len(b.Users)+len(b.Dirs)+len(b.Files)+len(b.Units) > 0 {
			t.Errorf("home %q, unit %q: Render added to the bundle before refusing", tc.home, tc.unit)
		}
		if _, err := renderSystemd(&Lego{Home: tc.home, Unit: tc.unit, DeployHook: "/opt/hook"}); err != nil {
			t.Errorf("home %q, unit %q, with a hook: %v", tc.home, tc.unit, err)
		}
	}
}
