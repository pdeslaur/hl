package restic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func service() modules.Service {
	return modules.Service{Name: "svc", UID: 2099, Host: modules.Host{Name: "pi"}, Owner: "svc:svc", Home: "/home/svc", Config: "/home/svc/.config"}
}

// finish runs the backup's Finish for a pod with volumes, returning the
// bundle.
func finish(t *testing.T, b *Backup, volumes ...string) (*bundle.Bundle, error) {
	t.Helper()
	p := &pod.Pod{Name: "svc"}
	for _, v := range volumes {
		p.Volume(v)
	}
	out := &bundle.Bundle{}
	mb := modules.NewBuilder(out, "svc", map[string]string{})
	if err := b.Extend(service(), p, mb); err != nil {
		return nil, err
	}
	if err := b.Finish(service(), p, mb); err != nil {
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
// restic to skip, and the offsite copy.
func TestFinish(t *testing.T) {
	b := &Backup{
		Repository: "/srv/backups", Password: modules.Secret{Op: "op://v/i/p"},
		Exclude: []string{"cache"},
		Offsite: &Offsite{Bucket: "backups", Audience: "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/q"},
	}
	out, err := finish(t, b, "data", "cache", "caddy")
	if err != nil {
		t.Fatal(err)
	}
	if env := file(t, out, "/etc/restic-svc.env"); !strings.HasPrefix(env, "RESTIC_REPOSITORY=/srv/backups/svc\nRESTIC_PASSWORD=") {
		t.Errorf("env:\n%s", env)
	}
	if u := file(t, out, "/etc/systemd/system/svc-backup.service"); !strings.Contains(u, "--host pi") || !strings.Contains(u, "/home/svc/.config") {
		t.Errorf("backup unit:\n%s", u)
	}
	restore := file(t, out, RestoreUnitFile("svc"))
	if !strings.Contains(restore, "volume create --ignore svc-data\n") || !strings.Contains(restore, "volume create --ignore svc-caddy\n") || strings.Contains(restore, "svc-cache") {
		t.Errorf("restore unit doesn't restore exactly data and caddy:\n%s", restore)
	}
	file(t, out, "/home/svc/.local/share/containers/storage/volumes/svc-cache/.nobackup")
	if env := file(t, out, "/etc/restic-svc-offsite.env"); !strings.HasPrefix(env, "RESTIC_REPOSITORY=gs:backups:/svc\n") {
		t.Errorf("offsite env:\n%s", env)
	}
	file(t, out, "/etc/systemd/system/svc-offsite.timer")
	var units []string
	for _, u := range out.Units {
		units = append(units, u.Name)
	}
	if strings.Join(units, " ") != "svc-backup.timer svc-offsite.timer" {
		t.Errorf("units = %v", units)
	}
}

// TestFinishRefusesUnknownExclude checks that an excluded volume must be one
// of the pod's.
func TestFinishRefusesUnknownExclude(t *testing.T) {
	b := &Backup{Repository: "/srv/backups", Password: modules.Secret{Op: "op://v/i/p"}, Exclude: []string{"cache"}}
	if _, err := finish(t, b, "data"); err == nil || !strings.Contains(err.Error(), `backup.exclude names "cache"`) {
		t.Errorf("err = %v, want the unknown volume named", err)
	}
}

// TestDeclined checks backup: false: decoded as declined, rendering nothing,
// asking for nothing, and leaving every volume unbacked.
func TestDeclined(t *testing.T) {
	var b Backup
	if err := json.Unmarshal([]byte("false"), &b); err != nil {
		t.Fatal(err)
	}
	if !b.Declined {
		t.Fatalf("backup: false decoded as %+v", b)
	}
	out, err := finish(t, &b, "data")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 0 || len(out.Units) != 0 || len(out.Packages) != 0 {
		t.Errorf("declined backup renders %+v", out)
	}
	if b.Needs().Restic != nil {
		t.Error("declined backup asks for restic")
	}
	if got := b.Unbacked([]string{"data"}); len(got) != 1 {
		t.Errorf("unbacked = %v, want data", got)
	}
}

func TestRejectsUnknownFields(t *testing.T) {
	var b Backup
	if err := json.Unmarshal([]byte(`{"repository": "/srv", "pasword": {"op": "op://v/i/f"}}`), &b); err == nil || !strings.Contains(err.Error(), "pasword") {
		t.Errorf("err = %v, want the unknown field named", err)
	}
}
