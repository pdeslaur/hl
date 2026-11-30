// Package credentials extends a service with a credentials field: secrets
// sealed to its host's TPM, which systemd-creds decrypts into memory before
// its pod starts, each mounted into one of its containers.
package credentials

import (
	"embed"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.credentials", func() any { return new(Credentials) })
}

// ScriptPath decrypts a service's credential, sealed to the host's TPM,
// into a file in memory only one of its containers' users reads.
const ScriptPath = "/usr/local/sbin/hl-credentials"

var (
	//go:embed hl-credentials
	script string
	//go:embed *.tmpl
	files embed.FS
)

var tmpl = modules.Templates(files)

// Credentials mirrors a service's credentials field, by name.
type Credentials map[string]Credential

// Credential is a secret sealed to the host's TPM, decrypted into memory
// for one container.
type Credential struct {
	Container string `json:"container"`
	Path      string `json:"path"`
}

// line is a credential and the ids of the container reading it.
type line struct {
	Name, UID, GID string
}

// Needs asks for the script decrypting credentials.
func (c *Credentials) Needs() modules.Needs {
	if len(*c) == 0 {
		return modules.Needs{}
	}
	return modules.Needs{Modules: []modules.HostModule{{Name: "credentials", Module: &Script{}}}}
}

// Extend mounts each credential into its container and adds the system
// unit decrypting them, which the namespace's ready mark, and so the pod,
// waits for.
func (c *Credentials) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	if len(*c) == 0 {
		return nil
	}
	if s.NetNS == "" {
		return fmt.Errorf("credentials needs a macvlan network")
	}
	dir := path.Dir(s.NetNS) + "/credentials"
	var lines []line
	for _, name := range slices.Sorted(maps.Keys(*c)) {
		cred := (*c)[name]
		ct := p.Container(s.Name + "-" + cred.Container)
		if ct == nil {
			return fmt.Errorf("credential %s: no container %s", name, cred.Container)
		}
		for _, id := range []string{ct.User, ct.Group} {
			if _, err := strconv.Atoi(id); err != nil {
				return fmt.Errorf("credential %s: container %s's user and group must be numeric, not %q", name, cred.Container, id)
			}
		}
		mount := dir + "/" + name + ":" + cred.Path + ":ro"
		if ct.Relabel {
			mount += ",z"
		}
		ct.Volume = append(ct.Volume, mount)
		lines = append(lines, line{Name: name, UID: ct.User, GID: ct.Group})
	}

	system := bundle.Manager{Init: bundle.Systemd}
	unit := s.Name + "-credentials.service"
	data := map[string]any{"Name": s.Name, "CredentialsScript": ScriptPath, "CredentialsDir": dir, "Credentials": lines, "Service": unit, "NetNSBind": s.NetNSBind}
	if err := b.Template(bundle.File{Path: "/etc/systemd/system/" + unit, Owner: modules.RootOwner, Mode: 0o644, Reloads: &system},
		tmpl, "credentials.service.tmpl", data); err != nil {
		return err
	}
	b.Dir(bundle.Dir{Path: "/etc/systemd/system/" + s.NetNSBind + ".d", Owner: modules.RootOwner, Mode: 0o755})
	if err := b.Template(bundle.File{Path: "/etc/systemd/system/" + s.NetNSBind + ".d/credentials.conf", Owner: modules.RootOwner, Mode: 0o644, Reloads: &system},
		tmpl, "netns-bind.conf.tmpl", data); err != nil {
		return err
	}
	b.Unit(bundle.Unit{Manager: system, Name: unit, OnChange: bundle.Restart, Enable: true})
	return nil
}

// Script installs ScriptPath on a host whose services have credentials.
type Script struct{}

// Render adds the script.
func (*Script) Render(_ modules.Host, b *modules.Builder) error {
	b.File(bundle.File{Path: ScriptPath, Owner: modules.RootOwner, Mode: 0o755, Parts: []bundle.Part{bundle.Text(script)}})
	return nil
}
