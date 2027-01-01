package restic

import (
	"encoding/json"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("backup.restic", func() any { return new(Backup) })
}

// Backup mirrors #Restic, a service's backup.restic.
type Backup struct {
	Repository nfs.Path       `json:"repository"`
	Password   modules.Secret `json:"password"`
	Offsite    *Offsite       `json:"offsite,omitempty"`
	Report     *Report        `json:"report,omitempty"`
}

// Offsite mirrors #Restic.offsite.
type Offsite struct {
	Bucket   string `json:"bucket"`
	Audience string `json:"audience"`
}

// Needs asks for restic on the host, reporting where the backup says, and
// for an offsite copy, the SPIRE agent, which gives its unit a SPIFFE ID of
// its own.
func (b *Backup) Needs() modules.Needs {
	return modules.Needs{
		Modules: []modules.HostModule{{Name: "restic", Module: &Restic{Report: b.Report}}},
		SPIFFE:  b.Offsite != nil,
	}
}

// Shares returns the share holding the repository, if one does.
func (b *Backup) Shares() []nfs.Ref {
	if b.Repository.NFS == nil {
		return nil
	}
	return []nfs.Ref{*b.Repository.NFS}
}

// data is what the backup's templates read.
type data struct {
	Name, Host, Home, Config string
	UID                      int
	ResticEnv, OffsiteEnv    string
	Repository, VolumeDir    string
	// RepositoryBind is Repository as BindPaths= reads it.
	RepositoryBind string
	// RepositoryMounts is Repository as RequiresMountsFor= reads it: with its
	// specifiers escaped, but not its colons.
	RepositoryMounts string
	// Succeeded and Failed are the units reporting a run's result, up to the
	// run's name.
	Succeeded, Failed string
	// Excluded and Volumes are podman's names of the volumes the backup leaves
	// out and of those it restores.
	Excluded, Volumes []string
}

// bindPath escapes what BindPaths= gives a meaning to in a path: specifiers and
// the colon before a destination. #Restic.repository allows no whitespace,
// quotes or backslashes.
var bindPath = strings.NewReplacer("%", "%%", ":", `\:`)

// Back backs the service up every 6 hours, its volumes and ~/.config, into its own repository, <repository>/<name>,
// with its own password, and adds the unit restoring them, and the offsite
// copy. Only the service decrypts its repository: a compromised service reads
// no other's backups.
func (b *Backup) Back(s modules.Service, volumes, excluded []string, mb *modules.Builder) error {
	d := data{
		Name: s.Name, Host: s.Host.Name, Home: s.Home, Config: s.Config, UID: s.UID,
		ResticEnv:  "/etc/restic-" + s.Name + ".env",
		OffsiteEnv: "/etc/restic-" + s.Name + "-offsite.env",
		Repository: b.Repository.Dir + "/" + s.Name,
		VolumeDir:  s.Home + "/.local/share/containers/storage/volumes",
		Succeeded:  reportSucceeded,
		Failed:     reportFailed,
	}
	d.RepositoryBind = bindPath.Replace(d.Repository)
	d.RepositoryMounts = strings.ReplaceAll(d.Repository, "%", "%%")
	// The root-owned unit lists the excluded volumes, by their full paths, so
	// nothing the service writes decides what its backup skips.
	for _, v := range excluded {
		d.Excluded = append(d.Excluded, pod.VolumeName(s.Name, v))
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
	if err := unit(backup.BackupUnit(s.Name).Name, "backup.service.tmpl"); err != nil {
		return err
	}
	if err := unit(s.Name+"-backup.timer", "backup.timer.tmpl"); err != nil {
		return err
	}

	// Neither ~/.config, which hl writes on every apply, nor secrets, which
	// come from their providers, are restored.
	for _, v := range volumes {
		d.Volumes = append(d.Volumes, pod.VolumeName(s.Name, v))
	}
	if len(d.Volumes) > 0 {
		f := bundle.File{Path: backup.RestoreUnitFile(s.Name), Owner: modules.RootOwner, Mode: 0o644, Reloads: &system}
		if err := mb.Template(f, tmpl, "restore.service.tmpl", d); err != nil {
			return err
		}
	}

	if b.Offsite != nil {
		if err := b.offsite(s, d, mb, unit); err != nil {
			return err
		}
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
	agent, err := workloadidentity.Host()
	if err != nil {
		return err
	}
	// The SVID's audience is the provider's default allowed audience: its
	// name, as an https URL.
	creds, err := json.MarshalIndent(map[string]any{
		"type":               "external_account",
		"audience":           o.Audience,
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          "https://sts.googleapis.com/v1/token",
		"credential_source": map[string]any{"executable": map[string]any{
			"command":        agent.GCPSVID("https:" + o.Audience),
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
