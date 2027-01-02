package netns

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dhcpStubs are the commands the script runs. ip reads each namespace's
// addresses from files in $ROOT, keeps the host's routes in $ROOT/routes, and
// logs what it does in the service's namespace to $ROOT/service. sleep counts
// the seconds in $ROOT/slept, and moves the files in $ROOT/late into place
// after the third.
var dhcpStubs = map[string]string{
	"nsenter": `[ "$1 $2" = "--net=/proc/1/ns/net --" ] || exit 1
shift 2
HOST=host exec "$@"`,
	"ip": `cd "$ROOT"
case "${HOST:-service} $*" in
"host -4 -o addr show dev shim-eth0 scope global") cat shim4 ;;
"host -6 -o addr show dev shim-eth0 scope global") cat shim6 ;;
"host -4 -o route show default") cat default ;;
"host -"[46]" route replace "*" dev shim-eth0")
	grep -qxF "$4" routes || echo "$4" >>routes ;;
"host -"[46]" route del "*" dev shim-eth0")
	grep -qxF "$4" routes || exit 2
	grep -vxF "$4" routes >routes.new
	mv routes.new routes ;;
"service -6 -o addr show dev eth0 scope global") cat "$SERVICE6" ;;
"service -4 "*) echo "$*" >>service ;;
*) echo "unexpected ${HOST:-service} ip $*" >>unexpected; exit 1 ;;
esac`,
	"sleep": `echo "$1" >>"$ROOT/slept"
if [ "$(wc -l <"$ROOT/slept")" -eq 3 ] && [ -d "$ROOT/late" ]; then
	mv "$ROOT"/late/* "$ROOT/"
fi`,
}

const (
	shim4   = "3: shim-eth0    inet 10.20.0.9/22 metric 2048 brd 10.20.3.255 scope global dynamic shim-eth0\\       valid_lft 3600sec\n"
	shim6   = "3: shim-eth0    inet6 2001:db8::9/64 scope global dynamic mngtmpaddr \\       valid_lft 3600sec\n"
	gateway = "default via 10.20.0.1 dev eth0 proto dhcp src 10.20.0.8 metric 100 \n"

	// The services' IPv6 addresses, as SLAAC derives them from their MACs.
	app6   = "2001:db8:0:0:b03f:d8ff:fe00:1001"
	other6 = "2001:db8:0:0:b03f:d8ff:fe00:1002"
)

// own6 is an IPv6 address as ip lists it in the service's namespace.
func own6(addr string) string {
	return "2: eth0    inet6 " + addr + "/64 scope global dynamic mngtmpaddr \\       valid_lft 3600sec\n"
}

// dhcpHost is a directory standing in for the host, with two services, app
// and other.
type dhcpHost struct{ root string }

func newDHCPHost(t *testing.T) dhcpHost {
	t.Helper()
	h := dhcpHost{t.TempDir()}
	h.write(t, "script", dhcpScript)
	for name, body := range dhcpStubs {
		h.write(t, "bin/"+name, "#!/bin/bash\n"+body+"\n")
	}
	h.write(t, "shim4", shim4)
	h.write(t, "shim6", shim6)
	h.write(t, "default", gateway)
	h.write(t, "routes", "")
	h.write(t, "app6", own6("2001:db8::b03f:d8ff:fe00:1001"))
	h.write(t, "other6", own6("2001:db8::b03f:d8ff:fe00:1002"))
	for _, svc := range []string{"app", "other"} {
		if err := os.MkdirAll(filepath.Join(h.root, "run/hl", svc), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h dhcpHost) write(t *testing.T, path, text string) {
	t.Helper()
	path = filepath.Join(h.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// read returns a file's lines, none when there is no file.
func (h dhcpHost) read(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.root, path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// env is what the service's DHCP unit passes the script.
func (h dhcpHost) env(svc string) []string {
	mac := map[string]string{"app": "b2:3f:d8:00:10:01", "other": "b2:3f:d8:00:10:02"}[svc]
	return []string{"SHIM=shim-eth0", "RUN_DIR=" + h.root + "/run/hl/" + svc, "MAC=" + mac}
}

// event runs the script as the service's dhclient does, with the old and new
// addresses, and fails unless it exits 0.
func (h dhcpHost) event(t *testing.T, svc, reason, old, new string) {
	t.Helper()
	h.run(t, svc, reason, old, new, h.env(svc))
}

func (h dhcpHost) run(t *testing.T, svc, reason, old, new string, env []string) {
	t.Helper()
	cmd := exec.Command(filepath.Join(h.root, "script"))
	cmd.Env = append([]string{"PATH=" + h.root + "/bin:/usr/bin:/bin", "ROOT=" + h.root, "SERVICE6=" + svc + "6",
		"interface=eth0", "reason=" + reason}, env...)
	if old != "" {
		cmd.Env = append(cmd.Env, "old_ip_address="+old)
	}
	if new != "" {
		// The lease's mask covers every address: the script mustn't check with it.
		cmd.Env = append(cmd.Env, "new_ip_address="+new, "new_subnet_mask=0.0.0.0",
			"new_routers=10.20.0.77", "new_dhcp_lease_time=3600")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v, output %q", svc, reason, err, out)
	}
	if got := h.read(t, "unexpected"); len(got) > 0 {
		t.Fatalf("%s %s: %s", svc, reason, strings.Join(got, " "))
	}
}

// wantRoutes checks the host's routes, in any order.
func (h dhcpHost) wantRoutes(t *testing.T, want ...string) {
	t.Helper()
	got := h.read(t, "routes")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("host routes = %q, want %q", got, want)
	}
}

// TestDHCPScriptChecksAddresses checks which of the addresses a service
// reports the host routes, and that the service gets its own regardless.
func TestDHCPScriptChecksAddresses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ip, ipv6 string
		host           map[string]string
		want           []string
	}{
		{name: "on the subnets", ip: "10.20.3.5", want: []string{"10.20.3.5/32", app6 + "/128"}},
		{name: "off the IPv4 subnet", ip: "1.1.1.1", want: []string{app6 + "/128"}},
		{name: "just off the IPv4 subnet", ip: "10.20.4.5", want: []string{app6 + "/128"}},
		{name: "gateway", ip: "10.20.0.1", want: []string{app6 + "/128"}},
		{name: "second gateway", ip: "10.20.0.2", want: []string{app6 + "/128"}, host: map[string]string{
			"default": "default proto static \\\tnexthop via 10.20.0.1 dev eth0 weight 1 \\\tnexthop via 10.20.0.2 dev eth0 weight 1 \n"}},
		{name: "no default route", ip: "10.20.3.5", want: []string{app6 + "/128"}, host: map[string]string{"default": ""}},
		{name: "no shim address", ip: "10.20.3.5", host: map[string]string{"shim4": "", "shim6": ""}},
		{name: "extra IPv6 addresses", ip: "10.20.3.5", want: []string{"10.20.3.5/32", app6 + "/128"},
			ipv6: own6("2606:4700::1111") + own6("2001:db8::1") + own6("2606:4700::b03f:d8ff:fe00:1001") +
				own6("2001:db8::b03f:d8ff:fe00:1001") + own6("2001:db8::b03f:d8ff:fe00:1002")},
		{name: "every IPv6 prefix of the shim", ip: "10.20.3.5",
			ipv6: own6("2001:db8::b03f:d8ff:fe00:1001") + own6("fd00:1:2:3:b03f:d8ff:fe00:1001"),
			host: map[string]string{"shim6": shim6 + strings.Replace(shim6, "2001:db8::9/64", "fd00:1:2:3::9/64", 1) +
				strings.Replace(shim6, "2001:db8::9/64", "fd00::7/128", 1)},
			want: []string{"10.20.3.5/32", app6 + "/128", "fd00:1:2:3:b03f:d8ff:fe00:1001/128"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newDHCPHost(t)
			for path, text := range tc.host {
				h.write(t, path, text)
			}
			if tc.ipv6 != "" {
				h.write(t, "app6", tc.ipv6)
			}
			h.event(t, "app", "BOUND", "", tc.ip)
			h.wantRoutes(t, tc.want...)
			got := strings.Join(h.read(t, "service"), " ")
			for _, want := range []string{"addr replace " + tc.ip + "/0.0.0.0", "route replace default via 10.20.0.77"} {
				if !strings.Contains(got, want) {
					t.Errorf("the service's namespace got %q, want %q", got, want)
				}
			}
		})
	}
}

// TestDHCPScriptRemovesOwnRoutes checks that a service's routes follow its
// addresses, and that one it has no record of stays.
func TestDHCPScriptRemovesOwnRoutes(t *testing.T) {
	t.Parallel()
	h := newDHCPHost(t)
	h.event(t, "other", "BOUND", "", "10.20.0.6")
	others := []string{"10.20.0.6/32", other6 + "/128"}

	h.event(t, "app", "BOUND", "", "10.20.0.5")
	h.wantRoutes(t, append(others, "10.20.0.5/32", app6+"/128")...)

	// The old address is the lease's word, not the record's.
	h.event(t, "app", "RENEW", "10.20.0.6", "10.20.0.7")
	h.wantRoutes(t, append(others, "10.20.0.7/32", app6+"/128")...)

	// A restarted dhclient has no old address, and finds its route there.
	h.event(t, "app", "REBOOT", "", "10.20.0.7")
	h.wantRoutes(t, append(others, "10.20.0.7/32", app6+"/128")...)
	h.event(t, "app", "BOUND", "", "10.20.0.8")
	h.wantRoutes(t, append(others, "10.20.0.8/32", app6+"/128")...)

	// An address that fails the checks replaces one that passed.
	h.event(t, "app", "RENEW", "10.20.0.8", "1.1.1.1")
	h.wantRoutes(t, append(others, app6+"/128")...)

	h.event(t, "app", "RENEW", "1.1.1.1", "10.20.0.8")
	h.write(t, "app6", "")
	h.event(t, "app", "RENEW", "10.20.0.8", "10.20.0.8")
	h.wantRoutes(t, append(others, "10.20.0.8/32")...)

	h.event(t, "app", "EXPIRE", "10.20.0.6", "")
	h.wantRoutes(t, others...)
}

// TestDHCPScriptSharedAddress checks that an address two services recorded
// keeps its route until neither has it.
func TestDHCPScriptSharedAddress(t *testing.T) {
	t.Parallel()
	h := newDHCPHost(t)
	h.write(t, "app6", "")
	h.write(t, "other6", "")
	h.event(t, "other", "BOUND", "", "10.20.0.6")
	h.event(t, "app", "BOUND", "", "10.20.0.6")
	h.event(t, "app", "EXPIRE", "10.20.0.6", "")
	h.wantRoutes(t, "10.20.0.6/32")
	h.event(t, "other", "EXPIRE", "10.20.0.6", "")
	h.wantRoutes(t)
}

// TestDHCPScriptLateShim checks that a new lease waits for the shim's
// addresses and the host's gateway before routing, and checks against them.
func TestDHCPScriptLateShim(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ip string
		want     []string
	}{
		{"on the subnet", "10.20.0.5", []string{"10.20.0.5/32", app6 + "/128"}},
		{"gateway", "10.20.0.1", []string{app6 + "/128"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newDHCPHost(t)
			for path, text := range map[string]string{"shim4": shim4, "shim6": shim6, "default": gateway} {
				h.write(t, path, "")
				h.write(t, "late/"+path, text)
			}
			h.event(t, "app", "BOUND", "", tc.ip)
			h.wantRoutes(t, tc.want...)
			if got := len(h.read(t, "slept")); got != 3 {
				t.Errorf("waited %d s, want 3", got)
			}
		})
	}
}

// TestDHCPScriptKeepsCheckedRoutes checks that a renewal while the shim has no
// address keeps the routes already checked, and adds none.
func TestDHCPScriptKeepsCheckedRoutes(t *testing.T) {
	t.Parallel()
	h := newDHCPHost(t)
	h.event(t, "app", "BOUND", "", "10.20.0.5")
	h.write(t, "shim4", "")
	h.write(t, "shim6", "")
	h.event(t, "app", "RENEW", "10.20.0.5", "10.20.0.5")
	h.wantRoutes(t, "10.20.0.5/32", app6+"/128")
	h.event(t, "app", "RENEW", "10.20.0.5", "10.20.0.7")
	h.wantRoutes(t, app6+"/128")
}

// TestDHCPScriptNoShim checks that the script leaves the host alone without
// a shim.
func TestDHCPScriptNoShim(t *testing.T) {
	t.Parallel()
	h := newDHCPHost(t)
	h.run(t, "app", "BOUND", "", "10.20.0.5", nil)
	h.run(t, "app", "EXPIRE", "10.20.0.5", "", nil)
	h.wantRoutes(t)
	if got := h.read(t, "slept"); len(got) > 0 {
		t.Errorf("waited %d s, want none", len(got))
	}
}
