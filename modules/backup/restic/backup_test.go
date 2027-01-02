package restic

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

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
// the restore of every volume but the excluded ones, the offsite copy, and the
// private cache of all three units.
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

// TestRepositoryMounts checks that the backup, restore and offsite units
// require and wait for the mounts holding the configured repository, and no
// other.
func TestRepositoryMounts(t *testing.T) {
	for _, tt := range []struct{ name, repository, want string }{
		{"path", `"/srv/backups"`, "/srv/backups/svc"},
		{"share", `{"nfs": {"share": "other_share", "path": "services"}}`, "/mnt/nas/other_share/services/svc"},
		{"share named backups", `{"nfs": {"share": "backups"}}`, "/mnt/nas/backups/svc"},
		{"special characters", `"/srv/50%h:a"`, "/srv/50%%h:a/svc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &Backup{Password: modules.Secret{Op: "op://v/i/p"}, Offsite: &Offsite{Bucket: "backups", Audience: "//iam.googleapis.com/x"}}
			if err := json.Unmarshal([]byte(tt.repository), &b.Repository); err != nil {
				t.Fatal(err)
			}
			out, err := finish(t, b, nil, "data")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"After=network-online.target", "RequiresMountsFor=" + tt.want}
			for _, path := range []string{"/etc/systemd/system/svc-backup.service", "/etc/systemd/system/svc-offsite.service", backup.RestoreUnitFile("svc")} {
				u := file(t, out, path)
				var got []string
				for line := range strings.Lines(u) {
					if strings.HasPrefix(line, "After=") || strings.HasPrefix(line, "Requires") {
						got = append(got, strings.TrimSuffix(line, "\n"))
					}
				}
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("%s depends on %q, want %q", path, got, want)
				}
			}
		})
	}
}

// TestOffsiteIsolation checks what keeps a compromised service, whose user the
// offsite copy runs as, out of the copy's identity and its history: the
// capability the kernel's check needs, the sandbox and the retention.
func TestOffsiteIsolation(t *testing.T) {
	for _, tt := range []struct{ name, dir, bind string }{
		{"path", "/srv/backups", "/srv/backups/svc"},
		{"home", "/home/backups", "/home/backups/svc"},
		{"special characters", "/srv/50%h:a", `/srv/50%%h\:a/svc`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &Backup{
				Repository: nfs.Path{Dir: tt.dir}, Password: modules.Secret{Op: "op://v/i/p"},
				Offsite: &Offsite{Bucket: "backups", Audience: "//iam.googleapis.com/x"},
			}
			out, err := finish(t, b, nil, "data")
			if err != nil {
				t.Fatal(err)
			}
			u := file(t, out, "/etc/systemd/system/svc-offsite.service")
			lines := strings.Split(u, "\n")
			for _, want := range []string{
				"User=svc",
				"AmbientCapabilities=CAP_BLOCK_SUSPEND",
				"CapabilityBoundingSet=CAP_BLOCK_SUSPEND",
				"LimitCORE=0",
				"NoNewPrivileges=yes",
				"ProtectSystem=strict",
				"ProtectHome=tmpfs",
				"BindPaths=" + tt.bind,
				"PrivateTmp=yes",
				"RestrictNamespaces=yes",
			} {
				if !slices.Contains(lines, want) {
					t.Errorf("offsite unit lacks %q:\n%s", want, u)
				}
			}
			const forget = `ExecStartPost=restic forget \
  --retry-lock 1h \
  --tag svc \
  --group-by tags \
  --keep-within 1y \
  --keep-daily 7 \
  --keep-weekly 8 \
  --keep-monthly 24 \
  --keep-yearly 10
`
			if !strings.Contains(u, forget) {
				t.Errorf("offsite unit:\n%s\nwant it to hold:\n%s", u, forget)
			}
		})
	}
}

// TestExclude checks that the backup unit alone, which only root can change,
// says what the backup skips: exactly the excluded volumes, by their full
// paths, and no marker file.
func TestExclude(t *testing.T) {
	const volumes = "/home/svc/.local/share/containers/storage/volumes/"
	for _, tt := range []struct {
		name          string
		exclude, want []string
	}{
		{"none", nil, nil},
		{"one", []string{"cache"}, []string{"--exclude " + volumes + "svc-cache"}},
		{"two", []string{"cache", "keys"}, []string{"--exclude " + volumes + "svc-cache", "--exclude " + volumes + "svc-keys"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &Backup{Repository: nfs.Path{Dir: "/srv/backups"}, Password: modules.Secret{Op: "op://v/i/p"}}
			out, err := finish(t, b, tt.exclude, "data", "cache", "keys")
			if err != nil {
				t.Fatal(err)
			}
			// The whole command, so that a stray line can't end it early.
			want := "ExecStart=podman unshare restic backup \\\n  " + strings.Join(slices.Concat(
				[]string{"--retry-lock 1h", "--host pi", "--tag svc"}, tt.want, []string{volumes, "/home/svc/.config"},
			), " \\\n  ") + "\n#"
			if u := file(t, out, "/etc/systemd/system/svc-backup.service"); !strings.Contains(u, want) {
				t.Errorf("backup unit:\n%s\nwant it to hold:\n%s", u, want)
			}
			for _, f := range out.Files {
				if strings.HasPrefix(f.Path, volumes) {
					t.Errorf("the bundle writes %s into a volume", f.Path)
				}
			}
			for _, d := range out.Dirs {
				if strings.HasPrefix(d.Path, volumes) {
					t.Errorf("the bundle manages the volume directory %s", d.Path)
				}
			}
		})
	}
}

// TestRestoreUnit checks that the restore unit exists only when the backup holds
// volumes, which is how hl move and hl restore tell whether there is data to
// restore. The backup unit always does, for ~/.config.
func TestRestoreUnit(t *testing.T) {
	for _, tt := range []struct {
		name             string
		volumes, exclude []string
		want             bool
	}{
		{"no volumes", nil, nil, false},
		{"all excluded", []string{"cache"}, []string{"cache"}, false},
		{"one kept", []string{"data", "cache"}, []string{"cache"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &Backup{Repository: nfs.Path{Dir: "/srv/backups"}, Password: modules.Secret{Op: "op://v/i/p"}}
			out, err := finish(t, b, tt.exclude, tt.volumes...)
			if err != nil {
				t.Fatal(err)
			}
			file(t, out, "/etc/systemd/system/svc-backup.service")
			got := slices.ContainsFunc(out.Files, func(f bundle.File) bool { return f.Path == backup.RestoreUnitFile("svc") })
			if got != tt.want {
				t.Errorf("restore unit rendered = %t, want %t", got, tt.want)
			}
		})
	}
}

// TestReport checks that the token the backups report with is only in a file
// that root alone reads, which the report units load as a credential.
func TestReport(t *testing.T) {
	r := &Restic{Report: &Report{URL: "https://status.example.com", Token: modules.Secret{Op: "op://v/i/t"}}}
	out := &bundle.Bundle{}
	mb := modules.NewBuilder(out, "restic", map[string]string{})
	if err := r.Render(modules.Host{Name: "pi"}, mb); err != nil {
		t.Fatal(err)
	}
	if err := mb.Err(); err != nil {
		t.Fatal(err)
	}
	var auth bool
	for _, f := range out.Files {
		if f.Path != reportAuth {
			if f.Sensitive() {
				t.Errorf("%s holds a secret", f.Path)
			}
			continue
		}
		auth = true
		if f.Owner != modules.RootOwner || f.Mode != 0o600 {
			t.Errorf("%s is %s %o, want %s 600", f.Path, f.Owner, f.Mode, modules.RootOwner)
		}
		if got := f.Redacted(); got != "Authorization: Bearer REDACTED\n" {
			t.Errorf("%s = %q", f.Path, got)
		}
	}
	if !auth {
		t.Errorf("no file %s", reportAuth)
	}
	for name, success := range map[string]string{reportSucceeded: "true", reportFailed: "false"} {
		u := file(t, out, "/etc/systemd/system/"+name+".service")
		for _, want := range []string{
			"\nLoadCredential=auth:" + reportAuth + "\n",
			" -H @${CREDENTIALS_DIRECTORY}/auth ",
			"/backups_%i/external?success=" + success + "\"\n",
			"\nTimeoutStartSec=3min\n",
			"\nDynamicUser=yes\n",
		} {
			if !strings.Contains(u, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, u)
			}
		}
		if strings.Contains(u, "TOKEN") {
			t.Errorf("%s mentions the token:\n%s", name, u)
		}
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

// TestNeedsShare checks that restic asks for the share holding its
// repository, and for none when the repository is at a path.
func TestNeedsShare(t *testing.T) {
	for _, tt := range []struct {
		name, repository string
		want             []string
	}{
		{"path", `"/srv/backups"`, nil},
		{"share", `{"nfs": {"share": "backups", "path": "services"}}`, []string{"backups"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b Backup
			if err := json.Unmarshal([]byte(tt.repository), &b.Repository); err != nil {
				t.Fatal(err)
			}
			if got := b.Needs().Shares; !slices.Equal(got, tt.want) {
				t.Errorf("shares = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestValues checks which repository paths, audiences and report URLs
// #Restic accepts: they're written to files the host's units read.
func TestValues(t *testing.T) {
	def := moduletest.Definition(t, ".", "#Restic")
	const (
		audience = "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/q"
		url      = "https://status.example.com"
	)
	fields := []struct {
		name    string
		options func(value string) map[string]any
		accept  []string
		prefix  string // starts the refused values
	}{
		{
			"repository",
			func(v string) map[string]any { return map[string]any{"repository": v} },
			[]string{"/", "/srv/backups", "/srv/a+b@c,d:e", "/srv/sauvegardes-é", "/srv/$(cmd)"},
			"/srv/a",
		},
		{
			"repository.nfs.path",
			func(v string) map[string]any {
				return map[string]any{"repository": map[string]any{"nfs": map[string]any{"share": "backups", "path": v}}}
			},
			[]string{"services", "a/b+c@d,e:f", "é", "$(cmd)"},
			"a",
		},
		{
			"offsite.audience",
			func(v string) map[string]any {
				return map[string]any{"repository": "/srv", "offsite": map[string]any{"bucket": "lab-backups", "audience": v}}
			},
			[]string{audience},
			audience,
		},
		{
			"report.url",
			func(v string) map[string]any {
				return map[string]any{"repository": "/srv", "report": map[string]any{"url": v, "token": map[string]any{"env": "T"}}}
			},
			[]string{url, url + ":8443/gatus?a=b&c=%20"},
			url,
		},
	}
	for _, f := range fields {
		check := func(value string) error {
			options := f.options(value)
			options["password"] = map[string]any{"env": "P"}
			return def.Unify(cuecontext.New().Encode(options)).Validate(cue.Concrete(true))
		}
		for _, v := range f.accept {
			if err := check(v); err != nil {
				t.Errorf("%s %q refused: %v", f.name, v, err)
			}
		}
		for _, bad := range []string{" ", "\t", "\n", "\r", "\v", `"`, "'", `\`, "\x00", "\x1b", "\x7f", "\u0085"} {
			for _, v := range []string{f.prefix + bad, f.prefix + bad + "b"} {
				if check(v) == nil {
					t.Errorf("%s %q accepted", f.name, v)
				}
			}
		}
	}
}

// TestRepositoryIsOnlyAPath runs the backup unit's command creating the
// repository, on a path holding shell code: the code doesn't run, and only a
// missing repository is created.
func TestRepositoryIsOnlyAPath(t *testing.T) {
	dir := t.TempDir()
	repository := dir + "/$(touch ran);*&"
	out, err := finish(t, &Backup{Repository: nfs.Path{Dir: repository}, Password: modules.Secret{Op: "op://v/i/p"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	unit := file(t, out, "/etc/systemd/system/svc-backup.service")
	// RequiresMountsFor= only reads it as a path.
	if strings.Contains(strings.Replace(unit, "\nRequiresMountsFor="+repository+"/svc\n", "\n", 1), repository) {
		t.Errorf("backup unit holds the repository's path outside RequiresMountsFor=:\n%s", unit)
	}
	m := regexp.MustCompile(`(?m)^ExecStartPre=sh -c '(.*)'$`).FindStringSubmatch(unit)
	if m == nil {
		t.Fatalf("no shell command in the backup unit:\n%s", unit)
	}
	// systemd passes $$ on as $.
	script := strings.ReplaceAll(m[1], "$$", "$")

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "restic"), []byte("#!/bin/sh\necho \"restic $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func() string {
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "RESTIC_REPOSITORY=" + repository + "/svc"}
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, got)
		}
		return string(got)
	}
	if got := run(); got != "restic init\n" {
		t.Errorf("without a repository, ran %q, want restic init", got)
	}
	if err := os.MkdirAll(repository+"/svc", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repository+"/svc/config", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := run(); got != "" {
		t.Errorf("with a repository, ran %q, want nothing", got)
	}
	if _, err := os.Stat(dir + "/ran"); err == nil {
		t.Error("the code in the repository's path ran")
	}
}
