package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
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
