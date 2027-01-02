package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/bundle"
	clitesting "github.com/pdeslaur/hl/cli/testing"
	"github.com/pdeslaur/hl/internal/deploy"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/internal/wire"
	_ "github.com/pdeslaur/hl/modules/standard"
)

func TestOtherServiceHosts(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"pi01":    {Services: []string{"media"}},
			"pi02":    {Services: []string{"site"}},
			"vps":     {},
			"console": {},
		},
	}
	for _, tc := range []struct {
		host string
		want []string
	}{
		{host: "pi01", want: []string{"pi02"}},
		{host: "pi02", want: []string{"pi01"}},
		{host: "vps", want: []string{"pi01", "pi02"}},
	} {
		if got := otherServiceHosts(s, tc.host); !slices.Equal(got, tc.want) {
			t.Errorf("otherServiceHosts(%s) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestCandidateHosts(t *testing.T) {
	s := &spec.Spec{
		Hosts: map[string]spec.Host{
			"pi01": {Platform: bundle.Platform{Init: bundle.Systemd}, Services: []string{"media"}},
			"pi02": {Platform: bundle.Platform{Init: bundle.Systemd}},
			"kvm":  {Platform: bundle.Platform{Init: bundle.InitD}},
		},
		Services: map[string]json.RawMessage{"media": json.RawMessage(`{"module": "service", "host": "pi01"}`)},
	}
	// A host the spec gives no services may still run the service: the move
	// takes its last one. A JetKVM can't run one.
	got, err := candidateHosts(s, "media", nil)
	if err != nil || !slices.Equal(got, []string{"pi02"}) {
		t.Errorf("candidateHosts = %v, %v; want [pi02]", got, err)
	}
	got, err = candidateHosts(s, "media", []string{"pi02"})
	if err != nil || !slices.Equal(got, []string{"pi02"}) {
		t.Errorf("--from pi02 = %v, %v; want [pi02]", got, err)
	}
	for from, want := range map[string]string{"pi01": "is the host the spec places", "nope": "no host"} {
		if _, err := candidateHosts(s, "media", []string{from}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("--from %s: err = %v, want %q", from, err, want)
		}
	}
}

func TestMoveFollowUps(t *testing.T) {
	s, err := spec.Load(context.Background(), filepath.Join("..", "examples", "05-edge"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Homepage signs in with a JWT-SVID: its entries name its host's agent.
	got, err := moveFollowUps(s, "homepage")
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "hl apply spire-server") {
		t.Errorf("homepage: %q, %v; want the server applied", got, err)
	}
	// The server's own entries are its own.
	if got, err := moveFollowUps(s, "spire-server"); err != nil || len(got) != 0 {
		t.Errorf("spire-server: %q, %v; want nothing", got, err)
	}
}

func TestHostsHolding(t *testing.T) {
	dir := filepath.Join("..", "examples", "05-edge")
	s, err := spec.Load(context.Background(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(dir, "wireguard", "jellyfin.pub"))
	if err != nil {
		t.Fatal(err)
	}
	// The forwarder holds jellyfin's key as a peer's.
	if got := hostsHolding(s, strings.TrimSpace(string(key))); !slices.Equal(got, []string{"edge"}) {
		t.Errorf("hostsHolding(jellyfin's key) = %v, want [edge]", got)
	}
	if got := hostsHolding(s, ""); got != nil {
		t.Errorf("hostsHolding(no key) = %v, want none", got)
	}
}

// newLab returns a lab of fake hosts, and the config that connects to them.
func newLab(t *testing.T) (*clitesting.Lab, *config) {
	t.Helper()
	l := clitesting.NewLab(t)
	return l, &config{Spec: l.Dir, Cache: l.Cache, dial: l.Dial}
}

// What moving site changes, in order.
var (
	installSite = "new: apply packages of site"
	backupSite  = "old: run site-backup.service, then stay stopped"
	removeSite  = "old: apply removal of site"
	applySite   = "new: apply site, pod stopped"
	restoreSite = "new: run site-restore@latest.service, then start"
)

func TestMove(t *testing.T) {
	errFake := errors.New("fake failure")
	failed := []wire.Action{{Unit: "spire-agent.service", Verb: "start", Reason: "failed"}}
	for _, tc := range []struct {
		name  string
		args  []string
		setup func(l *clitesting.Lab)
		// want is every change to a host, in order.
		want []string
		// wantErr is in the error, or in what eachHost logs.
		wantErr string
	}{{
		name: "with data",
		args: []string{"site"},
		want: []string{installSite, backupSite, removeSite, applySite, restoreSite},
	}, {
		name:  "packages installed",
		args:  []string{"site"},
		setup: func(l *clitesting.Lab) { l.Hosts["new"].MissingPackages = false },
		want:  []string{backupSite, removeSite, applySite, restoreSite},
	}, {
		name: "without volumes",
		args: []string{"plain"},
		want: []string{"new: apply packages of plain", "old: apply removal of plain", "new: apply plain"},
	}, {
		name:    "volumes no backup holds",
		args:    []string{"scratch"},
		wantErr: "--discard-data",
	}, {
		name: "discarding data",
		args: []string{"scratch", "--discard-data"},
		want: []string{"new: apply packages of scratch", "old: apply removal of scratch", "new: apply scratch"},
	}, {
		name:  "old host gone",
		args:  []string{"site", "--old-host-gone"},
		setup: func(l *clitesting.Lab) { l.Hosts["old"].Unreachable = true },
		want:  []string{installSite, applySite, restoreSite},
	}, {
		name:    "on no host",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["old"].Has["site"] = false },
		wantErr: "site is on no host but new",
	}, {
		name:    "on several hosts",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["spare"].Has["site"] = true },
		wantErr: "site is on old, spare: hl remove it from all but one",
	}, {
		name:    "a host can't be asked",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["spare"].Unreachable = true },
		wantErr: "spare is unreachable",
	}, {
		name:    "new host unreachable",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Unreachable = true },
		wantErr: "new is unreachable",
	}, {
		name: "host layer with a file to change",
		args: []string{"site"},
		setup: func(l *clitesting.Lab) {
			l.Hosts["new"].Layer.Changes = []wire.Change{{Kind: wire.Create, Path: "/etc/netplan/60-hl.yaml"}}
		},
		wantErr: "hl host apply new first",
	}, {
		name: "host layer with a package to install",
		args: []string{"site"},
		setup: func(l *clitesting.Lab) {
			l.Hosts["new"].Layer.Changes = []wire.Change{{Kind: wire.Create, Path: "package vlan"}}
		},
		wantErr: "hl host apply new first",
	}, {
		name:  "host layer with a failed unit",
		args:  []string{"site"},
		setup: func(l *clitesting.Lab) { l.Hosts["new"].Layer.Actions = failed },
		want:  []string{installSite, backupSite, removeSite, applySite, restoreSite},
	}, {
		name:    "packages fail",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Fail["apply packages of site"] = errFake },
		want:    []string{installSite},
		wantErr: errFake.Error(),
	}, {
		name:    "reboot declined",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Fail["apply packages of site"] = clitesting.ErrRebootNeeded },
		want:    []string{installSite},
		wantErr: deploy.ErrReboot.Error(),
	}, {
		name:    "backup fails",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["old"].Fail["run site-backup.service, then stay stopped"] = errFake },
		want:    []string{installSite, backupSite},
		wantErr: errFake.Error(),
	}, {
		name:    "removal fails",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["old"].Fail["apply removal of site"] = errFake },
		want:    []string{installSite, backupSite, removeSite},
		wantErr: errFake.Error(),
	}, {
		name:    "apply fails",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Fail["apply site, pod stopped"] = errFake },
		want:    []string{installSite, backupSite, removeSite, applySite},
		wantErr: errFake.Error(),
	}, {
		name:    "restore fails",
		args:    []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Fail["run site-restore@latest.service, then start"] = errFake },
		want:    []string{installSite, backupSite, removeSite, applySite, restoreSite},
		wantErr: errFake.Error(),
	}} {
		t.Run(tc.name, func(t *testing.T) {
			l, cfg := newLab(t)
			if tc.setup != nil {
				tc.setup(l)
			}
			_, log, err := l.Run(t, moveCmd(cfg), tc.args...)
			checkFailure(t, err, log, tc.wantErr)
			if got := l.Changes(); !slices.Equal(got, tc.want) {
				t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// checkFailure checks that a command failed with want in its error or its
// log, or that it succeeded when want is empty.
func checkFailure(t *testing.T, err error, log, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Errorf("error = %v, want none; log:\n%s", err, log)
		}
		return
	}
	if err == nil {
		t.Errorf("succeeded, want an error with %q", want)
	} else if !strings.Contains(err.Error()+"\n"+log, want) {
		t.Errorf("error = %v, want %q in it or in the log:\n%s", err, want, log)
	}
}

func TestMoveDryRun(t *testing.T) {
	l, cfg := newLab(t)
	out, log, err := l.Run(t, moveCmd(cfg), "site", "--dry-run")
	checkFailure(t, err, log, "")
	if got := l.Changes(); len(got) > 0 {
		t.Errorf("a dry run changed hosts: %q", got)
	}
	asked := l.Asked()
	for _, want := range []string{"new: plan host layer", "old: plan removal of site", "new: plan site, pod stopped"} {
		if !slices.Contains(asked, want) {
			t.Errorf("%q not in the calls %q", want, asked)
		}
	}
	for _, want := range []string{"site on old: would stop and back up", "site on new: would restore latest and start"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q not in the output:\n%s", want, out)
		}
	}
}

func TestRunningHost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(l *clitesting.Lab)
		want  string // the host found, whose session alone stays open
	}{
		{name: "one", setup: func(*clitesting.Lab) {}, want: "old"},
		{name: "none", setup: func(l *clitesting.Lab) { l.Hosts["old"].Has["site"] = false }},
		{name: "several", setup: func(l *clitesting.Lab) { l.Hosts["spare"].Has["site"] = true }},
		{name: "asking fails", setup: func(l *clitesting.Lab) {
			l.Hosts["spare"].Fail["plan removal of site"] = errors.New("fake failure")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, cfg := newLab(t)
			tc.setup(l)
			old, err := runningHost(t.Context(), cfg, deployer(cfg), l.Spec(t), "site", "new", []string{"old", "spare"})
			if tc.want == "" {
				if err == nil {
					old.close()
					t.Errorf("found %s, want an error", old.name)
				}
				if open := l.OpenHosts(); len(open) > 0 {
					t.Errorf("sessions open on %v, want none", open)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer old.close()
			if old.name != tc.want {
				t.Errorf("found %s, want %s", old.name, tc.want)
			}
			if open := l.OpenHosts(); !slices.Equal(open, []string{tc.want}) {
				t.Errorf("sessions open on %v, want only %s", open, tc.want)
			}
			if _, err := old.sess.Status(t.Context(), []string{"site"}); err != nil {
				t.Errorf("using the session kept: %v", err)
			}
		})
	}
}

func TestCheckNotElsewhere(t *testing.T) {
	for _, tc := range []struct {
		name    string
		scopes  []string
		setup   func(l *clitesting.Lab)
		asked   []string
		wantErr string
	}{{
		name:   "only the host layer",
		scopes: []string{wire.ScopeHost},
	}, {
		name:   "already on the host",
		scopes: []string{"site"},
		setup:  func(l *clitesting.Lab) { l.Hosts["new"].Has["site"] = true },
		asked:  []string{"new: status site"},
	}, {
		name:   "on no host",
		scopes: []string{"site"},
		setup:  func(l *clitesting.Lab) { l.Hosts["old"].Has["site"] = false },
		asked:  []string{"new: status site", "old: status site", "spare: status site"},
	}, {
		// Only the service new to the host is asked about.
		name:    "on another host",
		scopes:  []string{wire.ScopeHost, "plain", "site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["new"].Has["plain"] = true },
		asked:   []string{"new: status plain site", "old: status site", "spare: status site"},
		wantErr: "site is on old: move it with hl move site",
	}, {
		name:    "another host can't be asked",
		scopes:  []string{"site"},
		setup:   func(l *clitesting.Lab) { l.Hosts["old"].Has["site"], l.Hosts["spare"].Unreachable = false, true },
		asked:   []string{"new: status site", "old: status site"},
		wantErr: "checking whether site already run on spare: spare is unreachable",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			l, cfg := newLab(t)
			if tc.setup != nil {
				tc.setup(l)
			}
			s := l.Spec(t)
			sess, closeSess, err := openSession(t.Context(), cfg, deployer(cfg), s, "new")
			if err != nil {
				t.Fatal(err)
			}
			defer closeSess()
			var ms []*deploy.Materialized
			for _, scope := range tc.scopes {
				ms = append(ms, &deploy.Materialized{Resolved: &wire.Resolved{Host: "new", Scope: scope}})
			}
			checkFailure(t, checkNotElsewhere(t.Context(), cfg, s, sess, ms), "", tc.wantErr)
			if got := l.Asked(); !slices.Equal(got, tc.asked) {
				t.Errorf("asked %q, want %q", got, tc.asked)
			}
		})
	}
}

// TestCommandsCheckNotElsewhere runs the commands that plan or apply a
// service on its new host while another still runs it, then once none does.
func TestCommandsCheckNotElsewhere(t *testing.T) {
	const elsewhere = "site is on old: move it with hl move site"
	for _, tc := range []struct {
		name string
		cmd  func(*config) *cobra.Command
		args []string
		// warns is whether the command only warns.
		warns bool
		// want is what the command changes once no other host runs the service.
		want []string
	}{
		{name: "plan", cmd: planCmd, args: []string{"site"}, warns: true},
		// Nobody answers whether to apply the plan.
		{name: "apply, asking", cmd: applyCmd, args: []string{"site"}},
		{name: "apply --yes", cmd: applyCmd, args: []string{"--yes", "site"}, want: []string{"new: apply site"}},
		{name: "restore", cmd: restoreCmd, args: []string{"site"}, want: []string{"new: apply site", restoreSite}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, cfg := newLab(t)
			out, log, err := l.Run(t, tc.cmd(cfg), tc.args...)
			if tc.warns {
				checkFailure(t, err, log, "")
				if !strings.Contains(out, "warning: "+elsewhere) {
					t.Errorf("no warning that %s in the output:\n%s", elsewhere, out)
				}
				if asked := l.Asked(); !slices.Contains(asked, "new: plan site") {
					t.Errorf("the service wasn't planned: %q", asked)
				}
			} else {
				checkFailure(t, err, log, elsewhere)
			}
			if got := l.Changes(); len(got) > 0 {
				t.Errorf("changed hosts while old runs the service: %q", got)
			}

			l.Hosts["old"].Has["site"] = false
			out, log, err = l.Run(t, tc.cmd(cfg), tc.args...)
			checkFailure(t, err, log, "")
			if strings.Contains(out, elsewhere) {
				t.Errorf("warned about a service on no other host:\n%s", out)
			}
			if got := l.Changes(); !slices.Equal(got, tc.want) {
				t.Errorf("changes = %q, want %q", got, tc.want)
			}
		})
	}
}
