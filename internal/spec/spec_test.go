package spec

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
)

func TestLoadLab(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("..", "..", "testdata", "lab"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	console, ok := s.Hosts["console"]
	if !ok {
		t.Fatalf("no console in %v", s.HostNames())
	}
	if want := (bundle.Platform{Arch: "arm", StateDir: "/userdata/hl", Init: bundle.InitD, LSM: bundle.NoLSM}); console.Platform != want {
		t.Errorf("platform = %+v, want %+v", console.Platform, want)
	}
	if console.SSH.Host != "console.example.com" || console.SSH.User != "root" || console.SSH.Bastion != nil {
		t.Errorf("ssh = %+v, want root@console.example.com, without a bastion", console.SSH)
	}

	// A bastion's options stay raw, for its provider to decode.
	relay, ok := s.Hosts["relay"]
	if !ok {
		t.Fatalf("no relay in %v", s.HostNames())
	}
	want := `{"provider":"oci","id":"ocid1.bastion.oc1.iad.example","region":"us-ashburn-1","profile":"DEFAULT"}`
	if got := string(relay.SSH.Bastion); got != want {
		t.Errorf("relay's bastion = %s, want %s", got, want)
	}

	// Defaults and wiring between instances come from CUE.
	var lego struct {
		Module     string   `json:"module"`
		Home       string   `json:"home"`
		Domains    []string `json:"domains"`
		DeployHook string   `json:"deployHook"`
		DNS        struct {
			Generic struct {
				Env struct {
					User struct {
						Text string `json:"text"`
					} `json:"HTTPREQ_USERNAME"`
				} `json:"env"`
			} `json:"generic"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(console.Modules["lego"], &lego); err != nil {
		t.Fatal(err)
	}
	if lego.Module != "certs.lego" || lego.Home != "/userdata/lego" || lego.DeployHook != "/userdata/lego/install-cert" ||
		lego.DNS.Generic.Env.User.Text != "console" || strings.Join(lego.Domains, ",") != "console.example.com" {
		t.Errorf("lego = %+v", lego)
	}

	// A service gets its name and its network's definition from the spec.
	var site struct {
		Name string  `json:"name"`
		Net  Network `json:"net"`
	}
	if err := json.Unmarshal(s.Services["site"], &site); err != nil {
		t.Fatal(err)
	}
	if site.Name != "site" || site.Net.Macvlan == nil || *site.Net.Macvlan != (Macvlan{}) || site.Net.Host != nil {
		t.Errorf("site = %+v", site)
	}

	// A host runs the services that name it.
	if got := strings.Join(slices.Sorted(slices.Values(s.Hosts["pi01"].Services)), ","); got != "dashboard,dns01proxy,media,notes,site,whoami" {
		t.Errorf("pi01's services = %s, want dashboard,dns01proxy,media,notes,site,whoami", got)
	}

	if got, want := s.Networks["vpn"].Macvlan, (Macvlan{VLAN: 20, MTU: 1384}); got == nil || *got != want {
		t.Errorf("vpn = %+v, want %+v", got, want)
	}

	// A host's link defaults to eth0.
	if pi01, pi02 := s.Hosts["pi01"].Link, s.Hosts["pi02"].Link; pi01 != "eth0" || pi02 != "end0" {
		t.Errorf("links = %q, %q, want eth0, end0", pi01, pi02)
	}
}

func TestLoadRejects(t *testing.T) {
	for _, tc := range []struct {
		dir  string
		want string
	}{
		{"initd-services", "_systemd.gatus"},
		{"bad-domain", "hosts.console.modules.lego.domains.0"},
		{"multiline-dns-env", "hosts.console.modules.lego.dns.generic: field not allowed"},
		{"multiline-dns-env-caddy", "services.gatus.https.caddy.acme.dns.generic: field not allowed"},
		{"lego-shell-email", "hosts.console.modules.lego.email"},
		{"unknown-field", "hosts.console.sudo"},
		{"bad-platform", "hosts.console.platform.init"},
		{"debian-netconfig", "hosts.pi01.platform.netconfig"},
		{"unknown-host", "pi09"},
		{"duplicate-uid", "_uids"},
		{"shared-name", "_names.pi01"},
		{"shared-port", `_ports."pi01:8080"`},
		{"mtls-one-end", "gatus->radarr"},
		{"mtls-undeclared", "gatus->radarr"},
		{"unknown-top-level", "domain"},
		{"shim-vlan", `_shims."pi01.dmz"`},
		{"unknown-share", `_shares."gatus.app./data"`},
		{"unknown-backup-share", `_shares."gatus.backup"`},
		{"unplaced-identity-server", `services."spire-server".host`},
		{"devid-without-key", "a.pem without its whole key"},
		{"mtls-host-unit", `_mtlsHostUnits."pi01->logs"`},
		{"sso-assertion", `services.gatus.https.auth.clientAssertion: a JWT-SVID as the client's credential needs sso.kind: "pocketid"`},
		{"sso-bearer", `services.gatus.https.bearer: checking access tokens needs sso.kind: "pocketid"`},
		{"bearer-with-auth", "services.gatus.https.auth"},
		{"hlet-without-lab", "services.gatus.hlet: hlet.actions needs the lab's hlet"},
		{"hlet-without-identity", "hlet needs the lab's identity"},
		{"hlet-unknown-read-only", "_hletReadOnly.pi09"},
		{"hlet-empty-admin-claims", "hlet.adminClaims"},
		{"hlet-read-only-actions", `services."spire-server".hlet.actions`},
		{"hlet-dashboard-stop", `services.gatus.hlet.actions.1: invalid value "stop"`},
		{"hlet-dashboard-without-https", "the dashboard, gatus, needs https"},
		{"apparmor-profile", `services.gatus.apparmor.profile: invalid value ".."`},
		{"forwarder-ssh-from", "hosts.relay.modules.forwarder.sshFrom.1"},
		{"nested-package", `package "other", want "homelab"`},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			_, err := Load(context.Background(), filepath.Join("testdata", tc.dir), t.TempDir())
			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error does not mention %q:\n%v", tc.want, err)
			}
		})
	}
}

// TestLoadFileNames checks the names a service's files take. TestFileNames in
// modules/service checks that its Go code takes the same ones.
func TestLoadFileNames(t *testing.T) {
	load := func(t *testing.T, name string) error {
		_, err := loadLabWith(t, fmt.Sprintf("services: notes: files: %q: \"x\"", name))
		return err
	}
	for _, name := range []string{"app.conf", "dir/app.conf", ".hidden", "..foo", "dir/...", ".dir/foo"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := load(t, name); err != nil {
				t.Error(err)
			}
		})
	}
	for _, name := range []string{".", "..", "./foo", "../foo", "dir/.", "dir/..", "", "/foo", "a/b/c", "../../../etc/foo", "foo\n"} {
		t.Run(fmt.Sprintf("rejects %q", name), func(t *testing.T) {
			t.Parallel()
			want := fmt.Sprintf("services.notes.files.%q: field not allowed", name)
			if err := load(t, name); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}

func TestLoadLink(t *testing.T) {
	const lab = "hosts: pi03: {platform: schema.#Ubuntu & {arch: \"arm64\"}, ssh: host: \"pi03\", link: %q}"
	load := func(t *testing.T, link string) (*Spec, error) {
		return loadLabWith(t, "import \"github.com/pdeslaur/hl/schema\"\n"+fmt.Sprintf(lab, link))
	}
	for _, link := range []string{"eth0", "enp1s0", "bond0.20", "abcdefghijklmno"} {
		t.Run(link, func(t *testing.T) {
			t.Parallel()
			s, err := load(t, link)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Hosts["pi03"].Link; got != link {
				t.Errorf("link = %q, want %q", got, link)
			}
		})
	}
	for _, link := range []string{"eth0;id>/tmp/pwn;", "../../cron.d/x", "eth0\nmethod=auto", "eth0\n", "-eth0", "", "abcdefghijklmnop"} {
		t.Run(fmt.Sprintf("rejects %q", link), func(t *testing.T) {
			t.Parallel()
			if _, err := load(t, link); err == nil || !strings.Contains(err.Error(), "hosts.pi03.link") {
				t.Errorf("err = %v, want one naming hosts.pi03.link", err)
			}
		})
	}
}

// TestLoadNames checks that the schema accepts and refuses names and paths as
// the service module's Render does.
func TestLoadNames(t *testing.T) {
	type names struct{ service, network, container, path, extra string }
	load := func(t *testing.T, n names) (*Spec, error) {
		return loadLabWith(t, fmt.Sprintf(`networks: %[2]q: macvlan: {}
services: %[1]q: {
	host: "pi01"
	uid:  2999
	network: %[2]q
	workloadidentity: {}
	containers: %[3]q: {image: "x.io/a", jwtSVID: {audience: "aud", path: %[4]q}}
	%[5]s
}
`, n.service, n.network, n.container, n.path, n.extra))
	}
	for _, n := range []names{
		{"2fauth", "2", "_init", "/", ""},
		{"my_App.x", "Lan_1.x", "App_1.x", "/run/My_token/id.jwt", ""},
		{strings.Repeat("a", 32), "...", "-a", "/a%b", `timeZone: "UTC"`},
	} {
		t.Run(n.service, func(t *testing.T) {
			t.Parallel()
			s, err := load(t, n)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := s.Services[n.service]; !ok {
				t.Errorf("no service %s", n.service)
			}
		})
	}
	for _, tc := range []struct {
		names
		want string
	}{
		{names{service: "web';id;'"}, `services."web';id;'".name: invalid value`},
		{names{service: strings.Repeat("a", 33)}, ".name: invalid value"},
		{names{service: "_web"}, `services."_web".name: invalid value`},
		{names{network: "../../cron.d/x"}, `services.web.network: invalid value "../../cron.d/x"`},
		{names{network: ".."}, `services.web.network: invalid value ".."`},
		{names{network: "a\n"}, "services.web.network: invalid value"},
		{names{container: "../../../x"}, `services.web.containers."../../../x": field not allowed`},
		{names{container: ".."}, `services.web.containers."..": field not allowed`},
		{names{container: "a\nb"}, `services.web.containers."a\nb": field not allowed`},
		{names{container: "a b", extra: `timeZone: "UTC"`}, `services.web.containers."a b": field not allowed`},
		{names{path: "token"}, "services.web.containers.app.jwtSVID.path: invalid value"},
		{names{path: "/token:rw"}, `services.web.containers.app.jwtSVID.path: invalid value "/token:rw"`},
		{names{path: "/a b"}, "services.web.containers.app.jwtSVID.path: invalid value"},
		{names{path: "/a\n"}, "services.web.containers.app.jwtSVID.path: invalid value"},
		{names{path: "/a\u00a0b"}, "services.web.containers.app.jwtSVID.path: invalid value"},
	} {
		n := tc.names
		n.service = cmp.Or(n.service, "web")
		n.network = cmp.Or(n.network, "test")
		n.container = cmp.Or(n.container, "app")
		n.path = cmp.Or(n.path, "/token")
		t.Run(fmt.Sprintf("rejects %q", tc.names), func(t *testing.T) {
			t.Parallel()
			if _, err := load(t, n); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

// TestLoadNAS checks that the schema accepts and refuses NAS settings as the
// NFS module's Render does.
func TestLoadNAS(t *testing.T) {
	type settings struct{ server, options, export, shareOptions, hostOptions, hostTmpfs string }
	load := func(t *testing.T, s settings) error {
		dir := t.TempDir()
		lab := fmt.Sprintf(`package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: host: "pi01.example.com"
	nas: {options: %[5]q, tmpfs: %[6]q}
}

nas: {server: %[1]q, options: %[2]q, shares: media: {export: %[3]q, options: %[4]q}}
`, s.server, s.options, s.export, s.shareOptions, s.hostOptions, cmp.Or(s.hostTmpfs, "/mnt"))
		if err := os.WriteFile(filepath.Join(dir, "lab.cue"), []byte(lab), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Load(context.Background(), dir, t.TempDir())
		return err
	}
	for _, s := range []settings{
		{server: "nas.example.com", export: "/"},
		{"192.0.2.1", "soft,_netdev", "/TV Shows", "hard", "soft,nolock", "/var/mnt"},
		{server: "[2001:db8::1]", export: `/a\b`},
		{server: "[fe80::1%eth0]", export: "/a"},
		{server: "[fe80::1%%br0]", export: "/a"},
	} {
		t.Run(s.server, func(t *testing.T) {
			t.Parallel()
			if err := load(t, s); err != nil {
				t.Error(err)
			}
		})
	}
	for _, tc := range []struct {
		settings
		want string
	}{
		{settings{server: "nas\nType=x"}, "nas.server: invalid value"},
		{settings{server: "nas\n"}, "nas.server: invalid value"},
		{settings{server: "-nas"}, "nas.server: invalid value"},
		{settings{server: "nas x"}, "nas.server: invalid value"},
		{settings{server: "nas/x"}, "nas.server: invalid value"},
		{settings{server: "fe80::1"}, "nas.server: invalid value"},
		{settings{options: "soft\nType=x"}, "nas.options: "},
		{settings{options: "soft, hard"}, "nas.options: "},
		{settings{options: "soft\u00a0"}, "nas.options: "},
		{settings{export: "media"}, "nas.shares.media.export: invalid value"},
		{settings{export: "/media\nEnvironment=LD_PRELOAD=/tmp/x.so"}, "nas.shares.media.export: invalid value"},
		{settings{export: "/media\r"}, "nas.shares.media.export: invalid value"},
		{settings{export: `/a\`}, "nas.shares.media.export: invalid value"},
		{settings{shareOptions: "hard\n"}, "nas.shares.media.options: invalid value"},
		{settings{shareOptions: "hard x"}, "nas.shares.media.options: invalid value"},
		{settings{hostOptions: "soft\nType=x"}, "hosts.pi01.nas.options: invalid value"},
		{settings{hostOptions: "soft x"}, "hosts.pi01.nas.options: invalid value"},
		{settings{hostTmpfs: "/mnt-x"}, "hosts.pi01.nas.tmpfs: invalid value"},
	} {
		s := tc.settings
		s.server = cmp.Or(s.server, "nas")
		s.export = cmp.Or(s.export, "/media")
		t.Run(fmt.Sprintf("rejects %q", tc.settings), func(t *testing.T) {
			t.Parallel()
			if err := load(t, s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

func TestLoadDevIDs(t *testing.T) {
	dir := filepath.Join("testdata", "devids")
	s, err := Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, "certs", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	type hostIdentity struct {
		DevID *struct {
			Certificate string `json:"certificate"`
			Public      []byte `json:"public"`
			Private     []byte `json:"private"`
		} `json:"devid"`
		X509POP *struct {
			Certificate string `json:"certificate"`
		} `json:"x509pop"`
		Next *struct {
			Certificate string `json:"certificate"`
		} `json:"next"`
	}
	var a, b, c hostIdentity
	if err := json.Unmarshal(s.Hosts["a"].Identity, &a); err != nil {
		t.Fatal(err)
	}
	if a.DevID == nil || a.DevID.Certificate != read("a.pem") || string(a.DevID.Public) != read("a.pub") || string(a.DevID.Private) != read("a.priv") {
		t.Errorf("a's DevID = %+v, want the one in certs/a.*", a.DevID)
	}
	if a.Next == nil || a.Next.Certificate != read("a.next.pem") {
		t.Errorf("a's next DevID = %+v, want certs/a.next.pem", a.Next)
	}
	if err := json.Unmarshal(s.Hosts["b"].Identity, &b); err != nil {
		t.Fatal(err)
	}
	if b.DevID == nil || b.DevID.Certificate == read("b.pem") || string(b.DevID.Public) != "p" {
		t.Errorf("b's DevID = %+v, want the spec's over certs/b.*", b.DevID)
	}
	if b.Next != nil {
		t.Errorf("b's next DevID = %+v, want none", b.Next)
	}
	if err := json.Unmarshal(s.Hosts["c"].Identity, &c); err != nil {
		t.Fatal(err)
	}
	if c.X509POP == nil || c.X509POP.Certificate == read("c.pem") {
		t.Errorf("c's x509pop = %+v, want the spec's over certs/c.pem", c.X509POP)
	}
	if c.Next == nil || c.Next.Certificate == read("c.next.pem") {
		t.Errorf("c's next certificate = %+v, want the spec's over certs/c.next.pem", c.Next)
	}
	if _, ok := s.Hosts["ghost"]; ok {
		t.Error("certs/ghost.* added a host")
	}
}

// TestLoadWireGuardKeys checks that wireguard/<name>.pub files supply the
// keys the lab doesn't set, and don't turn WireGuard on by themselves.
func TestLoadWireGuardKeys(t *testing.T) {
	const (
		fileKey = "mQ0Y3S8B1x2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7rs="
		specKey = "WIAVJVKsQ2xTzD4BA0K1GtBOFMGkdktNDCVfRHh4mx0="
	)
	load := func(t *testing.T, body string) *Spec {
		t.Helper()
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "wireguard"), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{
			"lab.cue":             "package lab\n\nimport \"github.com/pdeslaur/hl\"\n\nhl.#Lab\n" + body,
			"wireguard/relay.pub": fileKey + "\n",
			"wireguard/media.pub": fileKey + "\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s, err := Load(context.Background(), dir, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("spec over file", func(t *testing.T) {
		s := load(t, fmt.Sprintf("wireguard: {ipv6: \"fd00:99\", keys: media: %q}\n", specKey))
		var wg struct {
			Keys map[string]string `json:"keys"`
		}
		if err := json.Unmarshal(s.WireGuard, &wg); err != nil {
			t.Fatal(err)
		}
		if want := map[string]string{"relay": fileKey, "media": specKey}; !reflect.DeepEqual(wg.Keys, want) {
			t.Errorf("keys = %v, want %v", wg.Keys, want)
		}
	})

	t.Run("files alone", func(t *testing.T) {
		if s := load(t, ""); len(s.WireGuard) != 0 {
			t.Errorf("WireGuard = %s, want none", s.WireGuard)
		}
	})
}

func TestLoadMTLSCalls(t *testing.T) {
	s, err := Load(context.Background(), filepath.Join("testdata", "mtls-derived"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var gatus struct {
		MTLS struct {
			Calls map[string]struct {
				LocalPort int    `json:"localPort"`
				Address   string `json:"address"`
				SPIFFEID  string `json:"spiffeID"`
			} `json:"calls"`
		} `json:"mtls"`
	}
	if err := json.Unmarshal(s.Services["gatus"], &gatus); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		callee, address, id string
		localPort           int
	}{
		// The caller's own listener and target, at the callee's DNS name.
		{"radarr", "media.example.com:9444", "spiffe://lab.example.com/svc/radarr", 7879},
		// The callee's port, on its host's address.
		{"sonarr", "pi01.example.com:9443", "spiffe://lab.example.com/svc/sonarr", 8989},
		// Set by the caller.
		{"lidarr", "lidarr.internal:9443", "spiffe://lab.example.com/svc/lidarr", 8686},
	} {
		c := gatus.MTLS.Calls[tc.callee]
		if c.Address != tc.address || c.SPIFFEID != tc.id || c.LocalPort != tc.localPort {
			t.Errorf("call to %s = %+v, want %s, %s, %d", tc.callee, c, tc.address, tc.id, tc.localPort)
		}
	}

	var radarr struct {
		MTLS struct {
			Callers map[string]struct {
				ID string `json:"id"`
			} `json:"callers"`
		} `json:"mtls"`
	}
	if err := json.Unmarshal(s.Services["radarr"], &radarr); err != nil {
		t.Fatal(err)
	}
	if id := radarr.MTLS.Callers["gatus"].ID; id != "spiffe://lab.example.com/svc/gatus" {
		t.Errorf("radarr's caller gatus has ID %q, want the lab's", id)
	}
}

// TestLoadMTLSHletCaller checks that a service's mTLS callers can name hlet,
// which hl rather than a host module runs, and still not a unit its host
// doesn't have.
func TestLoadMTLSHletCaller(t *testing.T) {
	const caller = `services: site: mtls: callers: "pi01-hlet": {host: {name: "pi01", unit: %q}, port: 9448}`

	s, err := loadLabWith(t, fmt.Sprintf(caller, "hlet"))
	if err != nil {
		t.Fatal(err)
	}
	var site struct {
		MTLS struct {
			Callers map[string]struct {
				ID string `json:"id"`
			} `json:"callers"`
		} `json:"mtls"`
	}
	if err := json.Unmarshal(s.Services["site"], &site); err != nil {
		t.Fatal(err)
	}
	if got, want := site.MTLS.Callers["pi01-hlet"].ID, "spiffe://example.com/host/pi01/hlet"; got != want {
		t.Errorf("site's caller pi01-hlet has ID %q, want %q", got, want)
	}

	want := `_mtlsHostUnits."pi01-hlet->site"`
	if _, err := loadLabWith(t, fmt.Sprintf(caller, "nope")); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("unknown unit err = %v, want %s", err, want)
	}
}

// Files in subdirectories join the package at the top, with their own
// imports and their embeds relative to themselves.
//
// The spec is copied out of hl's repository: inside it, hl's packages are of
// the spec's own module, and CUE resolves their imports differently.
func TestLoadNested(t *testing.T) {
	for name, modDir := range map[string]string{
		"without module": "",
		"own module":     filepath.Join("testdata", "own-module", "cue.mod"),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "nested"))); err != nil {
				t.Fatal(err)
			}
			if modDir != "" {
				if err := os.CopyFS(filepath.Join(dir, "cue.mod"), os.DirFS(modDir)); err != nil {
					t.Fatal(err)
				}
			}
			s, err := Load(context.Background(), dir, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			checkNested(t, s)
		})
	}
}

// checkNested checks the services of testdata/nested's spec.
func checkNested(t *testing.T, s *Spec) {
	t.Helper()
	if got := strings.Join(slices.Sorted(slices.Values(s.Hosts["pi01"].Services)), ","); got != "dns,web" {
		t.Errorf("pi01's services = %s, want dns,web", got)
	}
	var web struct {
		Containers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"containers"`
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(s.Services["web"], &web); err != nil {
		t.Fatal(err)
	}
	if got := web.Containers["web"].Env["OWNER"]; got != "LAB" {
		t.Errorf("OWNER = %q, want LAB", got)
	}
	if got := web.Containers["web"].Env["DNS"]; got != "pi01:53" {
		t.Errorf("DNS = %q, want pi01:53", got)
	}
	if got := web.Files["index.html"]; got != "<h1>web</h1>\n" {
		t.Errorf("index.html = %q, want the embedded file", got)
	}
}

// Files and folders whose names start with "." or "_" aren't part of the spec,
// so their package, which would be refused, doesn't matter.
func TestLoadNestedSkips(t *testing.T) {
	for _, path := range []string{"_drafts/x.cue", ".hidden/x.cue", "sub/_x.cue", "sub/.x.cue"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range map[string]string{
				"lab.cue": `
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: mini01: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "mini01.example.com"
}
`,
				path: "package other\n",
			} {
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Load(context.Background(), dir, t.TempDir()); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestLoadWorkloads(t *testing.T) {
	writeSpec := func(t *testing.T, body string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "lab.cue"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	dir := writeSpec(t, `
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: mini01: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "mini01.example.com"
}

workloads: "issue-worker": {
	module: "agents.agent"
	host:   "mini01"
	extra:  "ok"
}
`)
	s, err := Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Hosts["mini01"].Workloads, []string{"issue-worker"}) {
		t.Errorf("mini01 workloads = %v, want [issue-worker]", s.Hosts["mini01"].Workloads)
	}
	var w struct {
		Module string `json:"module"`
		Name   string `json:"name"`
		Host   string `json:"host"`
		Extra  string `json:"extra"`
	}
	if err := json.Unmarshal(s.Workloads["issue-worker"], &w); err != nil {
		t.Fatal(err)
	}
	if w.Module != "agents.agent" || w.Name != "issue-worker" || w.Host != "mini01" || w.Extra != "ok" {
		t.Errorf("workload = %+v", w)
	}

	// Unknown host is rejected by _placement.
	badHost := writeSpec(t, `
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: mini01: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "mini01.example.com"
}

workloads: worker: {
	module: "agents.agent"
	host:   "missing"
}
`)
	if _, err := Load(context.Background(), badHost, t.TempDir()); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("unknown host err = %v, want missing", err)
	}

	// Name collision with a host is rejected by _names.
	collision := writeSpec(t, `
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: mini01: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "mini01.example.com"
}

workloads: mini01: {
	module: "agents.agent"
	host:   "mini01"
}
`)
	if _, err := Load(context.Background(), collision, t.TempDir()); err == nil || !strings.Contains(err.Error(), "_names.mini01") {
		t.Errorf("name collision err = %v, want _names.mini01", err)
	}
}

// TestPlaceRejects calls place directly, since the CUE schema rejects these
// specs before Load reaches it.
func TestPlaceRejects(t *testing.T) {
	type options = map[string]json.RawMessage
	unknown := json.RawMessage(`{"host": "nowhere"}`)
	undecodable := json.RawMessage(`{"host": 1}`)
	for _, tc := range []struct {
		name                string
		services, workloads options
		want                string // the start of the error
	}{
		{"service on an unknown host", options{"web": unknown}, nil, `service web: no host "nowhere" in the spec`},
		{"workload on an unknown host", nil, options{"job": unknown}, `workload job: no host "nowhere" in the spec`},
		{"service that doesn't decode", options{"web": undecodable}, nil, "service web: json: cannot unmarshal number"},
		{"workload that doesn't decode", nil, options{"job": undecodable}, "workload job: json: cannot unmarshal number"},
		{"services first, sorted", options{"web": unknown, "dns": unknown}, options{"api": unknown}, `service dns: no host "nowhere" in the spec`},
		{"workloads sorted", nil, options{"job": unknown, "api": unknown}, `workload api: no host "nowhere" in the spec`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Spec{Hosts: map[string]Host{"console": {}}, Services: tc.services, Workloads: tc.workloads}
			if err := s.place(); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("place() = %v, want %q", err, tc.want)
			}
		})
	}
}

// loadLabWith loads a copy of the test lab with a file that adds body.
func loadLabWith(t *testing.T, body string) (*Spec, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "testdata", "lab"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.cue"), []byte("package lab\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(context.Background(), dir, t.TempDir())
}

// spireEntry is a registration entry in the SPIRE server's entries.json, with
// every field it has.
type spireEntry = map[string]any

func newSPIREEntry(id, spiffeID, parentID, selector string) spireEntry {
	return spireEntry{"id": id, "spiffeID": spiffeID, "parentID": parentID, "selectors": []any{selector}}
}

// exportedEntries returns the SPIRE entries of the identities exported under
// the paths agent and job, and the parents of pi01's and pi02's own entries, in
// order.
func exportedEntries(t *testing.T, s *Spec) (exported []spireEntry, parents map[string][]string) {
	t.Helper()
	var server struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(s.Services["spire-server"], &server); err != nil {
		t.Fatal(err)
	}
	var entries []spireEntry
	if err := json.Unmarshal([]byte(server.Files["entries.json"]), &entries); err != nil {
		t.Fatal(err)
	}

	parents = map[string][]string{}
	ids := map[string]bool{}
	for _, e := range entries {
		id := e["id"].(string)
		if ids[id] {
			t.Errorf("two entries have the ID %s", id)
		}
		ids[id] = true
		if strings.HasPrefix(id, "hl-agent_") || strings.HasPrefix(id, "hl-job_") {
			exported = append(exported, e)
		}
		for _, h := range []string{"pi01", "pi02"} {
			if strings.HasPrefix(id, "hl-host-"+h+"-journal-upload") {
				parents[h] = append(parents[h], e["parentID"].(string))
			}
		}
	}
	if len(parents["pi01"]) != 2 || len(parents["pi02"]) != 1 {
		t.Fatalf("parents = %v, want two for pi01 and one for pi02", parents)
	}
	return exported, parents
}

// TestLoadUnitIdentities checks the SPIRE entries of the identities that
// hosts' modules and workloads export for units.
func TestLoadUnitIdentities(t *testing.T) {
	t.Run("entries", func(t *testing.T) {
		// pi02 and pi02-b, and the names c and b-c, are the same joined with "-".
		// worker's option reads the SPIRE server's service, whose files hold
		// the entries: a condition on workloads could be caught in that cycle.
		// It exports claude for the same unit as the fleet.
		s, err := loadLabWith(t, `
import "github.com/pdeslaur/hl/schema"

hosts: "pi02-b": {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: host: "pi02-b.example.com"
	identity: devid: {certificate: _devid.pi02, public: '\x00', private: '\x00'}
}
#Fleet: {
	module: "agents.fleet"
	uid:    int
	agents: [string]: {...}
	let fleet = agents
	#exports: spiffe: identities: agent: {for name, _ in fleet {(name): "user@\(uid).service"}}
}
hosts: pi01: modules: fleet: #Fleet & {uid: 3000, agents: {claude: {}, codex: {}}}
hosts: pi02: modules: fleet: #Fleet & {uid: 3001, agents: {claude: {}, "b-c": {}}}
hosts: "pi02-b": modules: fleet: #Fleet & {uid: 3002, agents: c: {}}
workloads: worker: {
	module: "agents.agent"
	host:   "pi02"
	server: services["spire-server"].host
	#exports: spiffe: identities: {
		agent: {"Solo_1.x": "worker.service", claude: "user@3001.service"}
		job: claude: "worker.service"
	}
}
`)
		if err != nil {
			t.Fatal(err)
		}
		got, parents := exportedEntries(t, s)
		pi01, pi02 := parents["pi01"], parents["pi02"][0]
		want := []spireEntry{
			newSPIREEntry("hl-agent_unit_0_4_pi01_claude", "spiffe://example.com/agent/claude", pi01[0], "systemd:id:user@3000.service"),
			newSPIREEntry("hl-agent_unit_1_4_pi01_claude", "spiffe://example.com/agent/claude", pi01[1], "systemd:id:user@3000.service"),
			newSPIREEntry("hl-agent_unit_0_4_pi01_codex", "spiffe://example.com/agent/codex", pi01[0], "systemd:id:user@3000.service"),
			newSPIREEntry("hl-agent_unit_1_4_pi01_codex", "spiffe://example.com/agent/codex", pi01[1], "systemd:id:user@3000.service"),
			newSPIREEntry("hl-agent_unit_0_4_pi02_Solo_1.x", "spiffe://example.com/agent/Solo_1.x", pi02, "systemd:id:worker.service"),
			newSPIREEntry("hl-agent_unit_0_4_pi02_b-c", "spiffe://example.com/agent/b-c", pi02, "systemd:id:user@3001.service"),
			newSPIREEntry("hl-agent_unit_0_4_pi02_claude", "spiffe://example.com/agent/claude", pi02, "systemd:id:user@3001.service"),
			newSPIREEntry("hl-job_unit_0_4_pi02_claude", "spiffe://example.com/job/claude", pi02, "systemd:id:worker.service"),
			// pi02-b has pi02's certificate, so its SPIRE agent has the same ID.
			newSPIREEntry("hl-agent_unit_0_6_pi02-b_c", "spiffe://example.com/agent/c", pi02, "systemd:id:user@3002.service"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("entries = %v\nwant %v", got, want)
		}
	})

	refuses := func(name, body, want string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := loadLabWith(t, body)
			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error does not mention %q:\n%v", want, err)
			}
		})
	}
	for kind, format := range map[string]string{
		"module":   `hosts: pi02: modules: fleet: {module: "agents.fleet", #exports: spiffe: identities: %q: %q: "a.service"}`,
		"workload": `workloads: worker: {module: "agents.agent", host: "pi02", #exports: spiffe: identities: %q: %q: "a.service"}`,
	} {
		for _, name := range []string{"", ".", "..", "a b", "a/b", "a:b", "é", "a\n"} {
			refuses(fmt.Sprintf("%s refuses %q", kind, name), fmt.Sprintf(format, "agent", name), "_unitIdentities.pi02.agent.")
		}
		// A valid name, but it makes its entry's ID too long.
		refuses(kind+" refuses a long name", fmt.Sprintf(format, "agent", strings.Repeat("a", 250)), "modules/workloadidentity/spire/spire.cue")
		refuses(kind+" refuses an empty unit", strings.Replace(fmt.Sprintf(format, "agent", "claude"), "a.service", "", 1), "spiffe.identities.agent.claude")
		// The last three are hl's and SPIRE's own.
		for _, path := range []string{"", "..", "a_b", "a/b", "A", "svc", "host", "spire"} {
			refuses(fmt.Sprintf("%s refuses path %q", kind, path), fmt.Sprintf(format, path, "claude"), "_unitIdentities.pi02.")
		}
	}
	refuses("two units", `
hosts: pi02: modules: fleet: {module: "agents.fleet", #exports: spiffe: identities: agent: claude: "a.service"}
workloads: worker: {module: "agents.agent", host: "pi02", #exports: spiffe: identities: agent: claude: "b.service"}
`, "host pi02 exports the identity agent/claude for several units: a.service, b.service")
}
