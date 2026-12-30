package restic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/moduletest"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	_ "github.com/pdeslaur/hl/modules/workloadidentity/spire"
	"github.com/pdeslaur/hl/pod"
)

func service() modules.Service {
	return modules.Service{Name: "svc", UID: 2099, Host: modules.Host{Name: "pi"}, Owner: "svc:svc", Home: "/home/svc", Config: "/home/svc/.config"}
}

// finish runs the backup's Finish for a pod with volumes, excluding
// exclude, returning the bundle.
func finish(t *testing.T, b *Backup, exclude []string, volumes ...string) (*bundle.Bundle, error) {
	t.Helper()
	p := &pod.Pod{Name: "svc"}
	for _, v := range volumes {
		p.Volume(v)
	}
	out := &bundle.Bundle{}
	mb := modules.NewBuilder(out, "svc", map[string]string{})
	bk := &backup.Backup{Exclude: exclude, Impl: b}
	if err := bk.Finish(service(), p, mb); err != nil {
		return nil, err
	}
	return out, mb.Err()
}

func file(t *testing.T, b *bundle.Bundle, path string) string {
	t.Helper()
	for _, f := range b.Files {
		if f.Path == path {
			var text string
			for _, p := range f.Parts {
				text += p.Text
			}
			return text
		}
	}
	t.Fatalf("no file %s", path)
	return ""
}

// TestFinish checks the backup: its repository's environment, its units,
// the restore of every volume but the excluded ones, which are marked for
// restic to skip, the offsite copy, and the private cache of all three units.
func TestFinish(t *testing.T) {
	b := &Backup{
		Repository: nfs.Path{Dir: "/srv/backups"}, Password: modules.Secret{Op: "op://v/i/p"},
		Offsite: &Offsite{Bucket: "backups", Audience: "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/q"},
	}
	out, err := finish(t, b, []string{"cache"}, "data", "cache", "caddy")
	if err != nil {
		t.Fatal(err)
	}
	if env := file(t, out, "/etc/restic-svc.env"); !strings.HasPrefix(env, "RESTIC_REPOSITORY=/srv/backups/svc\nRESTIC_PASSWORD=") {
		t.Errorf("env:\n%s", env)
	}
	if u := file(t, out, "/etc/systemd/system/svc-backup.service"); !strings.Contains(u, "--host pi") || !strings.Contains(u, "/home/svc/.config") {
		t.Errorf("backup unit:\n%s", u)
	}
	restore := file(t, out, backup.RestoreUnitFile("svc"))
	if !strings.Contains(restore, "volume create --ignore svc-data\n") || !strings.Contains(restore, "volume create --ignore svc-caddy\n") || strings.Contains(restore, "svc-cache") {
		t.Errorf("restore unit doesn't restore exactly data and caddy:\n%s", restore)
	}
	file(t, out, "/home/svc/.local/share/containers/storage/volumes/svc-cache/.nobackup")
	if env := file(t, out, "/etc/restic-svc-offsite.env"); !strings.HasPrefix(env, "RESTIC_REPOSITORY=gs:backups:/svc\n") {
		t.Errorf("offsite env:\n%s", env)
	}
	file(t, out, "/etc/systemd/system/svc-offsite.timer")
	for _, path := range []string{"/etc/systemd/system/svc-backup.service", "/etc/systemd/system/svc-offsite.service", backup.RestoreUnitFile("svc")} {
		u := file(t, out, path)
		for _, want := range []string{"\nCacheDirectory=svc-restic\n", "\nCacheDirectoryMode=0700\n", `"XDG_CACHE_HOME=/var/cache/svc-restic"`} {
			if !strings.Contains(u, want) {
				t.Errorf("%s lacks %q:\n%s", path, want, u)
			}
		}
		if strings.Contains(u, "/tmp") {
			t.Errorf("%s uses /tmp, where any user can create its files first:\n%s", path, u)
		}
	}
	var units []string
	for _, u := range out.Units {
		units = append(units, u.Name)
	}
	if strings.Join(units, " ") != "svc-backup.timer svc-offsite.timer" {
		t.Errorf("units = %v", units)
	}
}

// TestDecode checks a backup field naming restic: decoded into the concept
// and restic, rejecting restic's unknown fields.
func TestDecode(t *testing.T) {
	var b backup.Backup
	if err := json.Unmarshal([]byte(`{"exclude": ["cache"], "restic": {"repository": "/srv", "password": {"op": "op://v/i/f"}}}`), &b); err != nil {
		t.Fatal(err)
	}
	if r, ok := b.Impl.(*Backup); !ok || r.Repository.Dir != "/srv" || len(b.Exclude) != 1 {
		t.Errorf("decoded %+v, %+v", b, b.Impl)
	}
	if m := modules.NeedsOf([]modules.Facet{&b}).Modules; len(m) != 1 || m[0].Name != "restic" {
		t.Error("backup doesn't ask for restic")
	}
	err := json.Unmarshal([]byte(`{"restic": {"repository": "/srv", "pasword": {"op": "op://v/i/f"}}}`), &b)
	if err == nil || !strings.Contains(err.Error(), "pasword") {
		t.Errorf("err = %v, want the unknown field named", err)
	}
}

// TestNeedsWhatItExports checks that restic asks for the SPIRE agent
// exactly when its offsite copy exports a unit for it.
func TestNeedsWhatItExports(t *testing.T) {
	def := moduletest.Definition(t, ".", "#Restic")
	for _, options := range []string{
		`{"repository": "/srv", "password": {"env": "P"}, "offsite": {"bucket": "lab-backups", "audience": "//iam.googleapis.com/x"}}`,
		`{"repository": "/srv", "password": {"env": "P"}}`,
	} {
		moduletest.CheckSPIFFE(t, def, options, new(Backup))
	}
}
