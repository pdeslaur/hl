package command

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/devid"
	"github.com/pdeslaur/hl/internal/wire"
)

// A command refuses an option it wouldn't obey before it reads its input or
// touches the host.
func TestRunRefusesOptionsWithoutEffect(t *testing.T) {
	const (
		noDryRun = "flag provided but not defined: -dry-run"
		noOut    = "flag provided but not defined: -out"
	)
	for _, tc := range []struct {
		cmd  string
		args []string
		want string
	}{
		{"manifest", []string{"--dry-run"}, noDryRun},
		{"status", []string{"--dry-run"}, noDryRun},
		{"restart", []string{"--dry-run"}, noDryRun},
		{"stop", []string{"--dry-run"}, noDryRun},
		{"run-stopped", []string{"--dry-run"}, noDryRun},
		{"devid", []string{"--dry-run"}, noDryRun},
		{"snapshot", []string{"--dry-run"}, noDryRun},
		{"manifest", []string{"--out", "f"}, noOut},
		{"status", []string{"--out", "f"}, noOut},
		{"restart", []string{"--out", "f"}, noOut},
		{"stop", []string{"--out", "f"}, noOut},
		{"run-stopped", []string{"--out", "f"}, noOut},
		{"devid", []string{"--out", "f"}, noOut},
		{"apply", []string{"--out", "f"}, noOut},
		// Options after a positional argument aren't parsed.
		{"stop", []string{"svc", "--dry-run"}, "usage: "},
		{"apply", []string{"svc", "--dry-run"}, "usage: "},
	} {
		t.Run(tc.cmd+" "+strings.Join(tc.args, " "), func(t *testing.T) {
			dir := t.TempDir()
			in := strings.NewReader("unread")
			args := append([]string{tc.cmd, "--state", "/state", "--root", dir}, tc.args...)
			err := Run(t.Context(), args, in, io.Discard)
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("Run: %v, want %q", err, tc.want)
			}
			if in.Len() != len("unread") {
				t.Error("it read its input")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("root holds %v, %v, want nothing", entries, err)
			}
		})
	}
}

func TestApplyTakesDryRun(t *testing.T) {
	var in, out bytes.Buffer
	if err := wire.WriteApply(&in, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []string{"apply", "--state", "/state", "--root", t.TempDir(), "--dry-run"}, &in, &out); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotTakesOut(t *testing.T) {
	file := filepath.Join(t.TempDir(), "snapshot.json")
	var stdout bytes.Buffer
	// --root doesn't prefix --out.
	if err := Run(t.Context(), []string{"snapshot", "--state", "/state", "--root", t.TempDir(), "--out", file}, strings.NewReader(""), &stdout); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", &stdout)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var snap wire.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Errorf("decoding the snapshot: %v", err)
	}
}

func TestDevidWritesX509PopKeysBelowRoot(t *testing.T) {
	root := t.TempDir()
	var stdout bytes.Buffer
	if err := Run(t.Context(), []string{"devid", "--state", "/state", "--root", root},
		strings.NewReader(`{"commonName":"srv01","x509pop":true}`), &stdout); err != nil {
		t.Fatal(err)
	}
	var c devid.Credential
	if err := json.Unmarshal(stdout.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	fp, err := devid.Fingerprint(c.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, devid.X509PopKey(fp))); err != nil {
		t.Errorf("no key below --root: %v", err)
	}
}
