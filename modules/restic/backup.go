package restic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/spire"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.backup", func() any { return new(Backup) })
}

// Backup mirrors #Backup, a service's backup field.
type Backup struct {
	// Declined is backup: false, the service acknowledging it keeps no
	// backups.
	Declined   bool            `json:"-"`
	Repository string          `json:"repository"`
	Password   modules.Secret  `json:"password"`
	Offsite    *Offsite        `json:"offsite,omitempty"`
	Report     *modules.Report `json:"report,omitempty"`
	Exclude    []string        `json:"exclude"`
}

// Offsite mirrors #Backup.offsite.
type Offsite struct {
	Bucket   string `json:"bucket"`
	Audience string `json:"audience"`
}

// UnmarshalJSON decodes backup: false as a declined backup, and a backup
// block rejecting unknown fields.
func (b *Backup) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "false" {
		*b = Backup{Declined: true}
		return nil
	}
	type plain Backup
	return modules.Strict(data, (*plain)(b))
}

// BackupUnit returns the unit backing up a service's volumes and ~/.config.
func BackupUnit(service string) bundle.Unit {
	return bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: service + "-backup.service"}
}

// RestoreUnit returns the unit restoring a service's backed-up volumes from
// a restic snapshot, "latest" or an ID. A service without any has none.
func RestoreUnit(service, snapshot string) bundle.Unit {
	return bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: service + "-restore@" + snapshot + ".service"}
}

// RestoreUnitFile is the path of the template of a service's restore units.
func RestoreUnitFile(service string) string {
	return "/etc/systemd/system/" + service + "-restore@.service"
}

// Unbacked returns the volumes no backup holds: none for a service that
// backs up, as excluded ones are meant to be left out, and all for one that
// declines backups.
func (b *Backup) Unbacked(volumes []string) []string {
	if b.Declined {
		return volumes
	}
	return nil
}

// Needs asks for restic, reporting where the backup says.
func (b *Backup) Needs() modules.Needs {
	if b.Declined {
		return modules.Needs{}
	}
	return modules.Needs{Restic: &modules.Restic{Report: b.Report}}
}

// Extend adds nothing: backups read the finished pod.
func (b *Backup) Extend(modules.Service, *pod.Pod, *modules.Builder) error { return nil }

// data is what the backup's templates read.
type data struct {
	Name, Host, Home, Config string
	UID                      int
	ResticEnv, OffsiteEnv    string
	Repository, VolumeDir    string
	Volumes                  []string
}

// Finish backs the service up every 6 hours, its named volumes but the
// excluded ones and ~/.config, into its own repository, <repository>/<name>,
// with its own password, and adds the unit restoring them, and the offsite
// copy. Only the service decrypts its repository: a compromised service reads
// no other's backups.
func (b *Backup) Finish(s modules.Service, p *pod.Pod, mb *modules.Builder) error {
	if b.Declined {
		return nil
	}
	volumeDir := s.Home + "/.local/share/containers/storage/volumes"
	d := data{
		Name: s.Name, Host: s.Host.Name, Home: s.Home, Config: s.Config, UID: s.UID,
		ResticEnv:  "/etc/restic-" + s.Name + ".env",
		OffsiteEnv: "/etc/restic-" + s.Name + "-offsite.env",
		Repository: b.Repository + "/" + s.Name,
		VolumeDir:  volumeDir,
	}
	system := bundle.Manager{Init: bundle.Systemd}
	unit := func(name, tmplName string) error {
		f := bundle.File{Path: "/etc/systemd/system/" + name, Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		return mb.Template(f, tmpl, tmplName, d)
	}

	mb.Package("restic")
	// The repository's environment, which systemd reads as root for the
	// backup and restore units.
	mb.File(bundle.File{Path: d.ResticEnv, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
		bundle.Text("RESTIC_REPOSITORY=" + d.Repository + "\nRESTIC_PASSWORD="),
		{Secret: b.Password.HMAC(s.Name)},
		bundle.Text("\n"),
	}})
	if err := unit(BackupUnit(s.Name).Name, "backup.service.tmpl"); err != nil {
		return err
	}
	if err := unit(s.Name+"-backup.timer", "backup.timer.tmpl"); err != nil {
		return err
	}

	// Every volume of the pod but the excluded ones, sidecars' included, such
	// as Caddy's certificates, so they aren't issued again. Neither
	// ~/.config, which hl writes on every apply, nor secrets, which come from
	// their providers, are restored.
	for _, v := range p.Volumes() {
		if !slices.Contains(b.Exclude, v) {
			d.Volumes = append(d.Volumes, s.Name+"-"+v)
		}
	}
	if len(d.Volumes) > 0 {
		f := bundle.File{Path: RestoreUnitFile(s.Name), Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		if err := mb.Template(f, tmpl, "restore.service.tmpl", d); err != nil {
			return err
		}
	}

	if b.Offsite != nil {
		if err := b.offsite(s, d, mb, unit); err != nil {
			return err
		}
	}

	// Excluded volumes are marked for restic to skip.
	for _, v := range b.Exclude {
		if !slices.Contains(p.Volumes(), v) {
			return fmt.Errorf("backup.exclude names %q, which no container mounts", v)
		}
		dir := volumeDir + "/" + s.Name + "-" + v
		mb.Dir(bundle.Dir{Path: dir, Owner: s.Owner, Mode: 0o700})
		mb.File(bundle.File{Path: dir + "/.nobackup", Owner: s.Owner, Mode: 0o644, Parts: []bundle.Part{bundle.Text("")}})
	}

	mb.Unit(bundle.Unit{Manager: system, Name: s.Name + "-backup.timer", OnChange: bundle.Start, Enable: true})
	if b.Offsite != nil {
		mb.Unit(bundle.Unit{Manager: system, Name: s.Name + "-offsite.timer", OnChange: bundle.Start, Enable: true})
	}
	return nil
}

// offsite copies the repository daily to the managed folder <name>/ of the
// bucket, with the same password, authenticating to Cloud Storage as
// spiffe://<trust domain>/backup/<name> through workload identity
// federation.
func (b *Backup) offsite(s modules.Service, d data, mb *modules.Builder, unit func(name, tmplName string) error) error {
	o := b.Offsite
	gcp := "/etc/restic-" + s.Name + "-gcp.json"
	password := func() bundle.Part {
		return bundle.Part{Secret: b.Password.HMAC(s.Name)}
	}
	mb.File(bundle.File{Path: d.OffsiteEnv, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
		bundle.Text("RESTIC_REPOSITORY=gs:" + o.Bucket + ":/" + s.Name + "\nRESTIC_PASSWORD="),
		password(),
		bundle.Text("\nRESTIC_FROM_REPOSITORY=" + d.Repository + "\nRESTIC_FROM_PASSWORD="),
		password(),
		bundle.Text("\nGOOGLE_APPLICATION_CREDENTIALS=" + gcp +
			"\nGOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES=1\n"),
	}})
	// The SVID's audience is the provider's default allowed audience: its
	// name, as an https URL.
	creds, err := json.MarshalIndent(map[string]any{
		"type":               "external_account",
		"audience":           o.Audience,
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          "https://sts.googleapis.com/v1/token",
		"credential_source": map[string]any{"executable": map[string]any{
			"command":        spire.GCPSVID + " https:" + o.Audience,
			"timeout_millis": 30000,
		}},
	}, "", "  ")
	if err != nil {
		return err
	}
	mb.File(bundle.File{Path: gcp, Owner: modules.RootOwner, Mode: 0o644, Parts: []bundle.Part{bundle.Text(string(creds) + "\n")}})
	if err := unit(s.Name+"-offsite.service", "offsite.service.tmpl"); err != nil {
		return err
	}
	return unit(s.Name+"-offsite.timer", "offsite.timer.tmpl")
}
