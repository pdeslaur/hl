package credentials

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// stubs are the commands hl-credentials runs that need root or a TPM.
// install, chown and systemd-creds record their arguments in $CALLS. install
// also plants a link to $PLANT, when set, under both of the credential's names,
// as the service's user can until the directory is root's. systemd-creds also
// writes the credential's name to its output, following links as the real one
// does.
var stubs = map[string]string{
	"install": `echo "install $*" >> "$CALLS"
for dir; do :; done
mkdir -p "$dir"
if [ -n "${PLANT:-}" ]; then
  ln -s "$PLANT/file" "$dir/key.tmp"
  ln -s "$PLANT" "$dir/key"
fi`,
	"chown": `echo "chown $*" >> "$CALLS"`,
	"id":    `echo 1000`,
	"systemd-creds": `echo "systemd-creds $*" >> "$CALLS"
echo "${2#--name=}" > "$4"`,
}

// decrypter runs the script with the stubs first on PATH.
type decrypter struct {
	bin, calls string
	// dir is the service's credentials directory.
	dir string
}

func newDecrypter(t *testing.T) decrypter {
	t.Helper()
	tmp := t.TempDir()
	d := decrypter{bin: filepath.Join(tmp, "bin"), calls: filepath.Join(tmp, "calls"), dir: filepath.Join(tmp, "svc", "credentials")}
	if err := os.Mkdir(d.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(d.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// run decrypts the credential name for a container running as root.
func (d decrypter) run(t *testing.T, name string, env ...string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script, "hl-credentials", "svc", d.dir, "0", "0", name)
	cmd.Env = append([]string{"PATH=" + d.bin + ":/usr/bin:/bin", "CALLS=" + d.calls}, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hl-credentials %s: %v, output %q", name, err, out)
	}
}

// check fails unless the credential name is a file of its own, holding its
// secret, that only its owner reads.
func (d decrypter) check(t *testing.T, name string) {
	t.Helper()
	file := filepath.Join(d.dir, name)
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o400 {
		t.Errorf("%s mode = %v, want a regular file with 0400", name, info.Mode())
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := name + "\n"; string(got) != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

// The directory is root's, and the service's group only passes through it.
// The file is the container's, decrypted from where the operator sealed it.
func TestOwners(t *testing.T) {
	d := newDecrypter(t)
	d.run(t, "key")
	d.check(t, "key")
	calls, err := os.ReadFile(d.calls)
	if err != nil {
		t.Fatal(err)
	}
	want := "install -d -m 0710 -o root -g svc " + d.dir + "\n" +
		"systemd-creds decrypt --name=key /etc/credstore.encrypted/svc-key.cred " + d.dir + "/key.tmp\n" +
		"chown 1000:1000 " + d.dir + "/key.tmp\n"
	if string(calls) != want {
		t.Errorf("calls = %q, want %q", calls, want)
	}
}

// Links the service's user planted before the directory was root's are
// removed, not followed.
func TestPlantedLinks(t *testing.T) {
	d := newDecrypter(t)
	target := t.TempDir()
	file := filepath.Join(target, "file")
	if err := os.WriteFile(file, []byte("root's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.run(t, "key", "PLANT="+target)
	d.check(t, "key")

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "root's\n" {
		t.Errorf("the link's target = %q, want it untouched", got)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o644 {
		t.Errorf("the link's target mode = %v, want it untouched", info.Mode())
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the linked directory holds %v, want only its own file", entries)
	}
}

// The script runs once per credential, so each keeps the ones before it.
func TestKeepsOtherCredentials(t *testing.T) {
	d := newDecrypter(t)
	d.run(t, "first")
	d.run(t, "second")
	d.check(t, "first")
	d.check(t, "second")
}
