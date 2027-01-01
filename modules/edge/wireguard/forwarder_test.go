package wireguard

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// forwarderStubs are the commands the forwarder's scripts run on the host.
// nft keeps the live ruleset's name in $ROOT/live and the fallback's SSH
// addresses in $ROOT/ssh. It refuses the normal ruleset while $ROOT/refuse
// exists, the fallback while any ruleset is live, and the address 192.0.2.1.
// The egress quota's live count is in $ROOT/used, missing while no quota is
// loaded. sync records the files it's given in $ROOT/synced.
var forwarderStubs = map[string]string{
	"nft": `case "$*" in
"-j list quota inet forwarder egress")
	[ -e "$ROOT/used" ] || exit 1
	echo '{"nftables": [{"quota": {"family": "inet", "name": "egress", "table": "forwarder",' \
		'"bytes": 1, "used": '"$(cat "$ROOT/used")"', "inv": true}}]}' ;;
"reset quota inet forwarder egress")
	[ -e "$ROOT/used" ] || exit 1
	echo 0 >"$ROOT/used" ;;
"list table inet forwarder") [ -e "$ROOT/live" ] ;;
"-f $ROOT/etc/forwarder/fallback.nft")
	[ ! -e "$ROOT/live" ] || exit 1
	echo fallback >"$ROOT/live" ;;
"-f "*)
	[ ! -e "$ROOT/refuse" ] || exit 1
	cp "$2" "$ROOT/loaded"
	echo normal >"$ROOT/live" ;;
"add rule inet forwarder fallback_ssh ip saddr 192.0.2.1 accept") exit 1 ;;
"add rule inet forwarder fallback_ssh ip saddr "*) echo "$8" >>"$ROOT/ssh" ;;
*) echo "unexpected nft $*" >&2; exit 1 ;;
esac`,
	"curl": `case "$*" in
*ipv4*) echo 198.51.100.0/24 ;;
esac`,
	"sync": `echo "$1" >>"$ROOT/synced"`,
}

// forwarderHost is a directory standing in for the host's root, holding what
// the forwarder renders with its paths moved there.
type forwarderHost struct{ root string }

func newForwarderHost(t *testing.T) forwarderHost {
	t.Helper()
	h := forwarderHost{t.TempDir()}
	f := &Forwarder{Interface: "eth0", ListenPort: 51820, EgressCap: 1, AllowCountries: []string{"ca"},
		SSHFrom: []string{"10.20.0.0/24", "192.0.2.1", "10.30.0.1"}}
	b := &bundle.Bundle{}
	if err := f.Render(modules.Host{Name: "relay"}, modules.NewBuilder(b, "relay", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	moved := strings.NewReplacer("/etc/forwarder/", h.root+"/etc/forwarder/", "/run/", h.root+"/run/",
		"/var/lib/forwarder", h.root+"/var/lib/forwarder", "/usr/local/sbin/", h.root+"/usr/local/sbin/")
	for _, file := range b.Files {
		if strings.HasPrefix(file.Path, "/etc/forwarder/") || strings.HasPrefix(file.Path, "/usr/local/sbin/") {
			h.write(t, file.Path, moved.Replace(file.Parts[0].Text))
		}
	}
	for name, body := range forwarderStubs {
		h.write(t, "/bin/"+name, "#!/bin/sh\n"+body+"\n")
	}
	if err := os.Mkdir(filepath.Join(h.root, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h forwarderHost) write(t *testing.T, path, text string) {
	t.Helper()
	path = filepath.Join(h.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// read returns a file's text, empty when there is none.
func (h forwarderHost) read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.root, path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// run runs one of the scripts, and fails unless it succeeds as wanted.
func (h forwarderHost) run(t *testing.T, succeeds bool, script string, args ...string) {
	t.Helper()
	cmd := exec.Command(filepath.Join(h.root, script), args...)
	cmd.Env = []string{"PATH=" + h.root + "/bin:/usr/bin:/bin", "ROOT=" + h.root}
	if out, err := cmd.CombinedOutput(); (err == nil) != succeeds {
		t.Fatalf("%s: err = %v, want success %t, output %q", script, err, succeeds, out)
	}
}

// state is the file the egress count is saved in.
const state = "/var/lib/forwarder/egress-used"

// TestFirewallEgressCount checks that the ruleset loads with the saved egress
// count, or zero when it's unreadable, and that the count is saved synced.
func TestFirewallEgressCount(t *testing.T) {
	for _, tc := range []struct{ name, saved, want string }{
		{"saved", "1234\n", "1234"},
		{"empty", "", "0"},
		{"corrupt", "12\x0034x\n", "0"},
		{"two lines", "12\n34\n", "0"},
		{"leading zero", "09\n", "0"},
		{"too large", "99999999999999999999\n", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newForwarderHost(t)
			h.write(t, state, tc.saved)
			h.run(t, true, script, "load")
			if got := h.read(t, "loaded"); !strings.Contains(got, " used "+tc.want+" bytes ") {
				t.Errorf("loaded, want %s bytes used:\n%s", tc.want, got)
			}
			if got := h.read(t, state); got != tc.want+"\n" {
				t.Errorf("saved count = %q, want %s", got, tc.want)
			}
			if got := h.read(t, "synced"); !strings.HasPrefix(got, h.root+state+".") {
				t.Errorf("synced %q, want the count's temporary file", got)
			}
		})
	}
}

// TestFirewallLiveEgressCount checks that loading and saving keep the live
// egress count over an older saved one.
func TestFirewallLiveEgressCount(t *testing.T) {
	for _, command := range []string{"load", "save"} {
		t.Run(command, func(t *testing.T) {
			h := newForwarderHost(t)
			h.write(t, state, "1234\n")
			h.write(t, "used", "5678\n")
			h.run(t, true, script, command)
			if got := h.read(t, state); got != "5678\n" {
				t.Errorf("saved count = %q, want the live 5678", got)
			}
			if command != "load" {
				return
			}
			if got := h.read(t, "loaded"); !strings.Contains(got, " used 5678 bytes ") {
				t.Errorf("loaded, want the live 5678 bytes used:\n%s", got)
			}
		})
	}
}

// TestFirewallSaveWithoutQuota checks that saving with no quota loaded leaves
// the saved egress count alone.
func TestFirewallSaveWithoutQuota(t *testing.T) {
	h := newForwarderHost(t)
	h.write(t, state, "1234\n")
	h.run(t, true, script, "save")
	if got := h.read(t, state); got != "1234\n" {
		t.Errorf("saved count = %q, want 1234 kept", got)
	}
}

// TestFirewallReset checks that the monthly reset clears both the live and
// the saved egress count.
func TestFirewallReset(t *testing.T) {
	h := newForwarderHost(t)
	h.write(t, state, "1234\n")
	h.write(t, "used", "5678\n")
	h.run(t, true, script, "reset")
	if got := h.read(t, "used"); got != "0\n" {
		t.Errorf("live count = %q, want 0", got)
	}
	if got := h.read(t, state); got != "0\n" {
		t.Errorf("saved count = %q, want 0", got)
	}
}

// TestFirewallFallback checks that a failed load with no ruleset live loads
// the fallback and still fails, and that the ruleset replaces it later.
func TestFirewallFallback(t *testing.T) {
	h := newForwarderHost(t)
	h.write(t, "refuse", "")
	for range 2 { // the unit's retry leaves the fallback as it is
		h.run(t, false, script, "load")
		if got := h.read(t, "live"); got != "fallback\n" {
			t.Fatalf("live = %q, want the fallback", got)
		}
		// 192.0.2.1, refused, doesn't keep the address after it out.
		if got := h.read(t, "ssh"); got != "10.20.0.0/24\n10.30.0.1\n" {
			t.Errorf("SSH accepted from %q, want both good addresses once", got)
		}
	}
	if err := os.Remove(filepath.Join(h.root, "refuse")); err != nil {
		t.Fatal(err)
	}
	h.run(t, true, script, "load")
	if got := h.read(t, "live"); got != "normal\n" {
		t.Errorf("live = %q, want the normal ruleset", got)
	}
}

// TestFirewallKeepsLiveRuleset checks that a failed load leaves a live
// ruleset alone.
func TestFirewallKeepsLiveRuleset(t *testing.T) {
	h := newForwarderHost(t)
	h.run(t, true, script, "load")
	h.write(t, "refuse", "")
	h.run(t, false, script, "load")
	if got := h.read(t, "live"); got != "normal\n" {
		t.Errorf("live = %q, want the normal ruleset", got)
	}
	if got := h.read(t, "ssh"); got != "" {
		t.Errorf("SSH rules added for %q, want none", got)
	}
}

// TestCountries checks that the list is synced on its own filesystem before
// it's renamed, and that a refused one restores the last.
func TestCountries(t *testing.T) {
	const dir = "/var/lib/forwarder/countries"
	h := newForwarderHost(t)
	h.run(t, true, countriesScript, "ca")
	if got := h.read(t, dir+"/countries.nft"); !strings.Contains(got, "198.51.100.0/24") {
		t.Errorf("list = %q, want the downloaded block", got)
	}
	if got := h.read(t, "synced"); !strings.HasPrefix(got, h.root+dir+".") {
		t.Errorf("synced %q first, want the list beside %s", got, dir)
	}

	h.write(t, dir+"/countries.nft", "last\n")
	h.write(t, "refuse", "")
	h.run(t, false, countriesScript, "ca")
	if got := h.read(t, dir+"/countries.nft"); got != "last\n" {
		t.Errorf("list = %q, want the last one restored", got)
	}
	if left, err := filepath.Glob(h.root + dir + "*"); err != nil || len(left) != 1 {
		t.Errorf("left %v, %v, want only the list's directory", left, err)
	}
}

// TestCountriesRefusesDownload checks that a bad download fails before
// anything is loaded, and keeps the last list.
func TestCountriesRefusesDownload(t *testing.T) {
	const (
		list  = "/var/lib/forwarder/countries/countries.nft"
		good4 = "198.51.100.0/24\n"
		good6 = "2001:db8::/32\n"
	)
	for _, tc := range []struct{ name, ipv4, ipv6 string }{
		{"IPv4 unexpected line", good4 + "<html>\n", good6},
		{"IPv4 invalid prefix", "198.51.100.0/33\n", good6},
		{"IPv4 only comments", "# ca\n\n", good6},
		{"IPv6 unexpected line", good4, good6 + "<html>\n"},
		{"IPv6 invalid prefix", good4, "2001:db8::/129\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newForwarderHost(t)
			h.write(t, "ipv4", tc.ipv4)
			h.write(t, "ipv6", tc.ipv6)
			h.write(t, "/bin/curl", `#!/bin/sh
case "$*" in
*ipv4*) cat "$ROOT/ipv4" ;;
*ipv6*) cat "$ROOT/ipv6" ;;
esac
`)
			h.write(t, list, "last\n")
			h.run(t, false, countriesScript, "ca")
			if got := h.read(t, list); got != "last\n" {
				t.Errorf("list = %q, want the last one kept", got)
			}
			if got := h.read(t, "loaded"); got != "" {
				t.Errorf("loaded, want nothing loaded:\n%s", got)
			}
		})
	}
}

// TestCountriesRefusedFirstList checks that a refused list with none before it
// is removed, so that the next load doesn't include it.
func TestCountriesRefusedFirstList(t *testing.T) {
	h := newForwarderHost(t)
	h.write(t, "refuse", "")
	h.run(t, false, countriesScript, "ca")
	// It was put in place, so the load is what failed.
	if got := h.read(t, "synced"); !strings.Contains(got, "/countries.nft\n") {
		t.Errorf("synced %q, want the new list", got)
	}
	list := filepath.Join(h.root, "/var/lib/forwarder/countries/countries.nft")
	if _, err := os.Stat(list); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat %s: err = %v, want no list", list, err)
	}
}
