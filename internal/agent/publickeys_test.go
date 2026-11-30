package agent

import (
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/wire"
)

func TestReportPublicKeys(t *testing.T) {
	// Alice's keys, RFC 7748 6.1.
	priv, _ := hex.DecodeString("77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a")
	pub, _ := hex.DecodeString("8520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a")

	a := &Agent{Root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(a.Root, "etc/wireguard"), 0o700); err != nil {
		t.Fatal(err)
	}
	// As wg genkey writes it.
	key := base64.StdEncoding.EncodeToString(priv) + "\n"
	if err := os.WriteFile(filepath.Join(a.Root, "etc/wireguard/wg0.key"), []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	bundles := []*wire.Resolved{{Scope: wire.ScopeHost, PublicKeys: []bundle.PublicKey{
		{Name: "wireguard/relay.pub", Kind: bundle.WireGuard, Path: "/etc/wireguard/wg0.key"},
		// Its unit hasn't generated it yet.
		{Name: "wireguard/media.pub", Kind: bundle.WireGuard, Path: "/etc/wireguard/media.key"},
	}}}
	reports := []*wire.Report{{Scope: wire.ScopeHost}}
	if err := a.reportPublicKeys(bundles, reports); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"wireguard/relay.pub": base64.StdEncoding.EncodeToString(pub)}
	if got := reports[0].PublicKeys; len(got) != 1 || got["wireguard/relay.pub"] != want["wireguard/relay.pub"] {
		t.Errorf("public keys = %v, want %v", got, want)
	}

	if err := os.WriteFile(filepath.Join(a.Root, "etc/wireguard/wg0.key"), []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.reportPublicKeys(bundles, []*wire.Report{{}}); err == nil {
		t.Error("a malformed key isn't an error")
	}
}
