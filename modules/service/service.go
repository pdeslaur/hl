// Package service renders a service: its user, network namespace, pod,
// containers, Caddy sidecar, backups and auto-updates. Its options are
// #Service in service.cue.
package service

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/netns"
	"github.com/pdeslaur/hl/modules/spire"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = modules.Templates(files)

// Service mirrors #Service.
type Service struct {
	Name string `json:"name"`
	// Host renders nothing here: hl.#Lab places the service by it.
	Host        string                  `json:"host"`
	Sidecars    Sidecars                `json:"sidecars"`
	UID         int                     `json:"uid"`
	Network     string                  `json:"network"`
	Net         Network                 `json:"net"`
	Ports       []int                   `json:"ports"`
	HTTPS       *HTTPS                  `json:"https,omitempty"`
	Tailnet     *Tailnet                `json:"tailnet,omitempty"`
	Files       map[string]File         `json:"files"`
	Secrets     map[string]PodmanSecret `json:"secrets"`
	Backup      *Backup                 `json:"backup,omitempty"`
	NoBackup    []string                `json:"noBackup"`
	Credentials map[string]Credential   `json:"credentials"`
	AppArmor    *AppArmor               `json:"apparmor,omitempty"`
	TimeZone    string                  `json:"timeZone,omitempty"`
	// Spiffe renders nothing here: spire.#Entries reads it.
	Spiffe        *Spiffe              `json:"spiffe,omitempty"`
	MTLS          *MTLS                `json:"mtls,omitempty"`
	Calls         map[string]Call      `json:"calls"`
	Keybroker     *Keybroker           `json:"keybroker,omitempty"`
	CloudflareSTS *CloudflareSTS       `json:"cloudflareSTS,omitempty"`
	Matrix        *Matrix              `json:"matrix,omitempty"`
	OIDCRelay     *OIDCRelay           `json:"oidcRelay,omitempty"`
	SMTP          *struct{}            `json:"smtp,omitempty"`
	WireGuard     *WireGuard           `json:"wireguard,omitempty"`
	Containers    map[string]Container `json:"containers"`
}

// Credential mirrors #Service.credentials: a secret sealed to the host's TPM,
// decrypted into memory for one container.
type Credential struct {
	Container string `json:"container"`
	Path      string `json:"path"`
}

// Keybroker mirrors #Service.keybroker.
type Keybroker struct {
	URL      string `json:"url"`
	SPIFFEID string `json:"spiffeID"`
}

// Sidecars mirrors schema.#Sidecars: the images of the containers hl adds.
type Sidecars struct {
	Caddy           string `json:"caddy"`
	Cloudflared     string `json:"cloudflared"`
	CloudflaredSVID string `json:"cloudflaredSVID"`
	Tailscale       string `json:"tailscale"`
	SMTPRelay       string `json:"smtpRelay"`
	Ghostunnel      string `json:"ghostunnel"`
	Keybroker       string `json:"keybroker"`
	MatrixRelay     string `json:"matrixRelay"`
	OIDCRelay       string `json:"oidcRelay"`
}

// Spiffe mirrors #Service.spiffe. It renders nothing here: spire.#Entries
// reads it.
type Spiffe struct {
	DNSNames []string `json:"dnsNames,omitempty"`
}

// MTLS mirrors #Service.mtls.
type MTLS struct {
	Port   int `json:"port,omitempty"`
	Target int `json:"target"`
	// Callers are keyed by the services' names; ghostunnel allows their IDs.
	Callers map[string]Caller `json:"callers"`
}

// Caller mirrors an entry of #Service.mtls.callers.
type Caller struct {
	ID          string            `json:"id"`
	Port        int               `json:"port,omitempty"`
	Target      int               `json:"target,omitempty"`
	Get         []string          `json:"get,omitempty"`
	Requests    []Request         `json:"requests,omitempty"`
	Query       map[string]string `json:"query,omitempty"`
	DropHeaders []string          `json:"dropHeaders,omitempty"`
}

// Request mirrors #Request.
type Request struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// limit names what limits the caller, get or requests, or is empty for a
// caller allowed everything.
func (c Caller) limit() string {
	switch {
	case len(c.Get) > 0:
		return "get"
	case len(c.Requests) > 0:
		return "requests"
	}
	return ""
}

// getPort is the first port the Caddy sidecar serves the limited callers on,
// those setting get or requests, on 127.0.0.1: the i-th of limited on
// getPort+i.
const getPort = 2020

// allow returns the SPIFFE IDs of the callers allowed everything, which the
// mtls sidecar accepts.
func (m *MTLS) allow() []string {
	var ids []string
	for _, c := range slices.Sorted(maps.Keys(m.Callers)) {
		if m.Callers[c].limit() == "" {
			ids = append(ids, m.Callers[c].ID)
		}
	}
	return ids
}

// limited returns the names of the callers setting get or requests, sorted.
func (m *MTLS) limited() []string {
	var names []string
	for _, c := range slices.Sorted(maps.Keys(m.Callers)) {
		if m.Callers[c].limit() != "" {
			names = append(names, c)
		}
	}
	return names
}

// Call mirrors an entry of #Service.calls.
type Call struct {
	LocalPort int    `json:"localPort"`
	Address   string `json:"address"`
	SPIFFEID  string `json:"spiffeID"`
}

// Network mirrors schema.#Network: one of its kinds is set.
type Network struct {
	Macvlan *Macvlan  `json:"macvlan,omitempty"`
	Host    *struct{} `json:"host,omitempty"`
}

// Macvlan mirrors schema.#Network.macvlan.
type Macvlan struct {
	VLAN int `json:"vlan,omitempty"`
	MTU  int `json:"mtu,omitempty"`
}

// Backup mirrors #Service.backup: nil without one.
type Backup struct {
	// Declined is backup: false, the service acknowledging it keeps no
	// backups.
	Declined   bool            `json:"-"`
	Repository string          `json:"repository"`
	Password   modules.Secret  `json:"password"`
	Offsite    *Offsite        `json:"offsite,omitempty"`
	Report     *modules.Report `json:"report,omitempty"`
}

// UnmarshalJSON decodes backup: false as a declined backup, and a backup
// block rejecting unknown fields, as the module's other options are.
func (b *Backup) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "false" {
		*b = Backup{Declined: true}
		return nil
	}
	type plain Backup
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode((*plain)(b))
}

// backsUp reports whether the service backs up.
func (s *Service) backsUp() bool { return s.Backup != nil && !s.Backup.Declined }

// Unbacked returns the named volumes no backup holds: all but those in
// noBackup, for a service that doesn't back up.
func (s *Service) Unbacked() []string {
	if s.backsUp() {
		return nil
	}
	var out []string
	for _, v := range s.namedVolumes() {
		if !slices.Contains(s.NoBackup, v) {
			out = append(out, v)
		}
	}
	return out
}

// Warnings warns of volumes no backup holds, unless the service declines
// backups with backup: false.
func (s *Service) Warnings() []string {
	if s.Backup != nil {
		return nil
	}
	if v := s.Unbacked(); len(v) > 0 {
		return []string{fmt.Sprintf("service %s: no backup holds volumes %v; set backup, list them in noBackup, or set backup: false", s.Name, v)}
	}
	return nil
}

// Offsite mirrors #Service.backup.offsite.
type Offsite struct {
	Bucket   string `json:"bucket"`
	Audience string `json:"audience"`
}

// HTTPS mirrors #HTTPS.
type HTTPS struct {
	Port    int      `json:"port"`
	Domains []string `json:"domains"`
	Routes  []Route  `json:"routes"`
	Auth    *Auth    `json:"auth,omitempty"`
	Tunnel  *Tunnel  `json:"tunnel,omitempty"`
	HTTP3   bool     `json:"http3"`
	Caddy   *Caddy   `json:"caddy,omitempty"`
	ACME    ACME     `json:"acme"`
}

// Caddy mirrors #HTTPS.caddy: options of the Caddy sidecar alone.
type Caddy struct {
	WriteIdle string `json:"writeIdle"`
}

// ACME mirrors #ACME: dns or internal.
type ACME struct {
	Email    string    `json:"email,omitempty"`
	DNS      *ACMEDNS  `json:"dns,omitempty"`
	Internal *struct{} `json:"internal,omitempty"`
}

// ACMEDNS mirrors #ACMEDNS: one provider, and Caddy's DNS-01 settings.
type ACMEDNS struct {
	Cloudflare         *Cloudflare `json:"cloudflare,omitempty"`
	CloudflareSTS      *struct{}   `json:"cloudflareSTS,omitempty"`
	Resolvers          []string    `json:"resolvers"`
	PropagationDelay   string      `json:"propagationDelay"`
	PropagationTimeout string      `json:"propagationTimeout"`
}

// Cloudflare mirrors #ACMEDNS.cloudflare.
type Cloudflare struct {
	Token modules.Secret `json:"token"`
}

// Tailnet mirrors #Service.tailnet.
type Tailnet struct {
	Port    int            `json:"port"`
	AuthKey modules.Secret `json:"authKey"`
}

// Tunnel mirrors #HTTPS.tunnel: a token or an id.
type Tunnel struct {
	Token *modules.Secret `json:"token,omitempty"`
	ID    string          `json:"id,omitempty"`
}

// CloudflareSTS mirrors #Service.cloudflareSTS.
type CloudflareSTS struct {
	URL      string `json:"url"`
	SPIFFEID string `json:"spiffeID"`
}

// Route mirrors #HTTPS.routes.
type Route struct {
	Port  int      `json:"port"`
	Paths []string `json:"paths"`
}

// PodmanSecret mirrors #PodmanSecret: a secret, parts joining secrets and
// text, or a secret the key broker derives.
type PodmanSecret struct {
	Op     string       `json:"op,omitempty"`
	Env    string       `json:"env,omitempty"`
	Parts  []SecretPart `json:"parts,omitempty"`
	Derive *Derive      `json:"derive,omitempty"`
}

// SecretPart mirrors #SecretPart: text, a secret, possibly hashed, or a
// derived secret.
type SecretPart struct {
	Text   string  `json:"text,omitempty"`
	Op     string  `json:"op,omitempty"`
	Env    string  `json:"env,omitempty"`
	HMAC   string  `json:"hmac,omitempty"`
	Bcrypt bool    `json:"bcrypt,omitempty"`
	Derive *Derive `json:"derive,omitempty"`
}

// secret returns the part's secret, unset for text or a derived secret.
func (p SecretPart) secret() modules.Secret { return modules.Secret{Op: p.Op, Env: p.Env} }

// Derive mirrors #Derive, and is a secret as keybroker fetch takes it.
type Derive struct {
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Bytes    int    `json:"bytes"`
	Encoding string `json:"encoding"`
}

// derived reports whether the key broker derives the secret, or part of it:
// it's then no podman secret, but an env file the fetch unit writes.
func (s PodmanSecret) derived() bool {
	if s.Derive != nil {
		return true
	}
	return slices.ContainsFunc(s.Parts, func(p SecretPart) bool { return p.Derive != nil })
}

// fetchPart is a part of a file keybroker fetch writes: text, or a derived
// secret.
type fetchPart struct {
	Text   string  `json:"text,omitempty"`
	Derive *Derive `json:"derive,omitempty"`
}

// fetchFile is a file keybroker fetch writes: Variable=<its parts>.
type fetchFile struct {
	Name     string      `json:"name"`
	Variable string      `json:"variable"`
	Parts    []fetchPart `json:"parts"`
}

// fetchParts returns a derived secret's parts. Joining one with a 1Password
// field would put the field in the fetch unit's environment, so it can't.
func (s PodmanSecret) fetchParts() ([]fetchPart, error) {
	if s.Derive != nil {
		return []fetchPart{{Derive: s.Derive}}, nil
	}
	var parts []fetchPart
	for _, p := range s.Parts {
		switch {
		case p.Derive != nil:
			parts = append(parts, fetchPart{Derive: p.Derive})
		case p.secret().IsSet():
			return nil, fmt.Errorf("joins a derived secret with the secret %s", p.secret().Bundle().Ref)
		case strings.ContainsAny(p.Text, "\n\r\x00"):
			return nil, fmt.Errorf("text %q spans lines, which an env file can't hold", p.Text)
		default:
			parts = append(parts, fetchPart{Text: p.Text})
		}
	}
	return parts, nil
}

func (s PodmanSecret) parts() ([]bundle.Part, error) {
	if s.Parts == nil {
		return []bundle.Part{{Secret: modules.Secret{Op: s.Op, Env: s.Env}.Bundle()}}, nil
	}
	return bundleParts(s.Parts)
}

// File mirrors an entry of #Service.files: text, or parts joining text and
// secrets.
type File struct {
	Text  string
	Parts []SecretPart
	// NoRestart leaves the pod running when the file changes: the app
	// watches it.
	NoRestart bool
	// Executable writes it 0755 rather than 0644: a script the container runs.
	Executable bool
}

// UnmarshalJSON decodes a string, or an object holding text or parts and
// restart and executable.
func (f *File) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &f.Text); err == nil {
		return nil
	}
	v := struct {
		Text       string       `json:"text"`
		Parts      []SecretPart `json:"parts"`
		Restart    *bool        `json:"restart"`
		Executable bool         `json:"executable"`
	}{}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	f.Text, f.Parts = v.Text, v.Parts
	f.NoRestart = v.Restart != nil && !*v.Restart
	f.Executable = v.Executable
	return nil
}

func (f File) parts() ([]bundle.Part, error) {
	if f.Parts == nil {
		return []bundle.Part{bundle.Text(f.Text)}, nil
	}
	return bundleParts(f.Parts)
}

func bundleParts(ps []SecretPart) ([]bundle.Part, error) {
	var parts []bundle.Part
	for _, p := range ps {
		switch {
		case p.Derive != nil:
			return nil, fmt.Errorf("derived secret %s: only containers read derived secrets, from env files", p.Derive.Name)
		case !p.secret().IsSet():
			parts = append(parts, bundle.Text(p.Text))
		case p.Bcrypt && p.HMAC == "":
			return nil, fmt.Errorf("secret %s: bcrypt hashes a derived password, but hmac is unset", p.secret().Bundle().Ref)
		default:
			secret := p.secret().HMAC(p.HMAC)
			secret.Bcrypt = p.Bcrypt
			parts = append(parts, bundle.Part{Secret: secret})
		}
	}
	return parts, nil
}

// AppArmor mirrors #Service.apparmor.
type AppArmor struct {
	Profile string `json:"profile"`
	Local   string `json:"local"`
}

// Health mirrors #Container.health.
type Health struct {
	Cmd         string `json:"cmd"`
	Interval    string `json:"interval,omitempty"`
	Timeout     string `json:"timeout,omitempty"`
	StartPeriod string `json:"startPeriod,omitempty"`
	Retries     int    `json:"retries,omitempty"`
}

// Auth mirrors #Auth.
type Auth struct {
	Issuer          string                    `json:"issuer"`
	ClientID        string                    `json:"clientID"`
	ClientSecret    *modules.Secret           `json:"clientSecret,omitempty"`
	ClientAssertion string                    `json:"clientAssertion,omitempty"`
	BypassPaths     []string                  `json:"bypassPaths"`
	BypassQuery     Ordered                   `json:"bypassQuery"`
	BypassHeaders   map[string]modules.Secret `json:"bypassHeaders"`
	SetHeaders      map[string]modules.Secret `json:"setHeaders"`
	Paths           []string                  `json:"paths"`
	ForwardClaims   map[string]string         `json:"forwardClaims"`
	LogoutPath      string                    `json:"logoutPath,omitempty"`
	CookieDomain    string                    `json:"cookieDomain,omitempty"`
	Refresh         bool                      `json:"refresh"`
	TouchIcon       string                    `json:"touchIcon,omitempty"`
}

// Container mirrors #Container.
type Container struct {
	Image      string `json:"image"`
	Entrypoint string `json:"entrypoint,omitempty"`
	Exec       string `json:"exec,omitempty"`
	User       string `json:"user"`
	Group      string `json:"group"`
	Caps       struct {
		Drop []string `json:"drop"`
		Add  []string `json:"add"`
	} `json:"caps"`
	NoNewPrivileges bool     `json:"noNewPrivileges"`
	AutoUpdate      string   `json:"autoUpdate"`
	Env             Ordered  `json:"env"`
	Mounts          []string `json:"mounts"`
	Devices         []string `json:"devices"`
	Secrets         []string `json:"secrets"`
	Sysctls         []string `json:"sysctls"`
	Health          *Health  `json:"health,omitempty"`
	Notify          string   `json:"notify,omitempty"`
	Oneshot         bool     `json:"oneshot"`
	Requires        []string `json:"requires"`
	BindsTo         []string `json:"bindsTo"`
	Upholds         []string `json:"upholds"`
	After           []string `json:"after"`
	ReloadSignal    string   `json:"reloadSignal,omitempty"`
	Reloads         []string `json:"reloads"`
	WorkloadAPI     bool     `json:"workloadAPI"`
	JWTSVID         *JWTSVID `json:"jwtSVID,omitempty"`
	StartTimeout    string   `json:"startTimeout,omitempty"`
	StopTimeout     int      `json:"stopTimeout,omitempty"`
	Relabel         bool     `json:"relabel"`
	Volumes         Ordered  `json:"volumes"`
}

// JWTSVID mirrors #Container.jwtSVID.
type JWTSVID struct {
	Audience string `json:"audience"`
	Path     string `json:"path"`
}

// paths are the names and locations derived from the service's name and uid.
type paths struct {
	Name, Host                   string
	UID                          int
	Home, Config                 string
	SystemdDir, QuadletDir       string
	PIDFile, NetnsDir, Ready     string
	NetNS, UTSNS, PinScript      string
	Network, Iface, Parent, MAC  string
	NetworkService, DHCPService  string
	DHCPScript, Shim             string
	ReadyService, ReadyPath, Pod string
	ResticEnv, Repository        string
	OffsiteEnv, GCPCredentials   string
	// The service's TPM-sealed credentials, decrypted into CredentialsDir by
	// CredentialsService before the namespace is marked ready.
	CredentialsDir, CredentialsService, CredentialsScript string
	Credentials                                           []credentialLine
}

// credentialLine is a credential and the container ids that read it.
type credentialLine struct {
	Name, UID, GID string
}

func (s *Service) paths(h modules.Host) paths {
	// The user writes the PID file. Root pins the namespaces it names into
	// NetnsDir, which root owns, and only ever enters them by those paths.
	dir := "/run/hl/" + s.Name
	p := paths{
		Name:           s.Name,
		Host:           h.Name,
		UID:            s.UID,
		Home:           "/home/" + s.Name,
		Config:         "/home/" + s.Name + "/.config",
		SystemdDir:     "/home/" + s.Name + "/.config/systemd/user",
		QuadletDir:     "/home/" + s.Name + "/.config/containers/systemd",
		PIDFile:        fmt.Sprintf("/run/user/%d/netns-%s.pid", s.UID, s.Name),
		NetnsDir:       dir,
		NetNS:          dir + "/net",
		UTSNS:          dir + "/uts",
		Ready:          dir + "/ready",
		PinScript:      netns.PinScript,
		Network:        s.Network,
		Iface:          "eth0",
		Parent:         h.Link,
		MAC:            fmt.Sprintf("b2:3f:d8:00:%02d:%02d", s.UID/100, s.UID%100),
		NetworkService: fmt.Sprintf("network-%s-%s.service", s.Name, s.Network),
		DHCPService:    fmt.Sprintf("dhcp-%s-%s.service", s.Name, s.Network),
		DHCPScript:     netns.DHCPScript,
		// A shim on the link, if the host has one, routes the host to the
		// service: the link alone can't. A VLAN's services are reached
		// through the router.
		Shim:               netns.Shim(h.Link),
		ReadyService:       s.Name + "-network-ready.service",
		ReadyPath:          s.Name + "-network-ready.path",
		Pod:                s.Name + "-pod.service",
		ResticEnv:          "/etc/restic-" + s.Name + ".env",
		OffsiteEnv:         "/etc/restic-" + s.Name + "-offsite.env",
		GCPCredentials:     "/etc/restic-" + s.Name + "-gcp.json",
		CredentialsDir:     dir + "/credentials",
		CredentialsService: s.Name + "-credentials.service",
		CredentialsScript:  netns.CredentialsScript,
	}
	if s.backsUp() {
		p.Repository = s.Backup.Repository + "/" + s.Name
	}
	if m := s.Net.Macvlan; m != nil && m.VLAN != 0 {
		p.Iface = fmt.Sprintf("eth%d", m.VLAN)
		p.Parent = fmt.Sprintf("%s.%d", h.Link, m.VLAN)
		p.Shim = ""
	}
	return p
}

// Needs asks for podman, a macvlan on a macvlan network, and restic for its
// backup, if it backs up.
func (s *Service) Needs() modules.Needs {
	n := modules.Needs{Podman: true, Macvlan: s.Net.Macvlan != nil}
	if s.backsUp() {
		n.Restic = &modules.Restic{Report: s.Backup.Report}
	}
	return n
}

// Render adds everything the service needs on the host.
//
// Units start in this order: the user's netns holder, the system units
// moving a macvlan into it and running DHCP, then the pod, which waits for
// the namespace to be ready. A change to a quadlet file or the Caddyfile
// restarts the pod; a change to the network or DHCP unit restarts that unit,
// which re-creates the macvlan inside the same namespace.
func (s *Service) Render(h modules.Host, b *modules.Builder) error {
	if h.Platform.Init != bundle.Systemd {
		return fmt.Errorf("services run under systemd; %s uses %s", h.Name, h.Platform.Init)
	}
	if err := s.checkNetwork(); err != nil {
		return err
	}
	macvlan := s.Net.Macvlan != nil
	p := s.paths(h)
	creds, err := s.credentialLines()
	if err != nil {
		return err
	}
	p.Credentials = creds
	r := renderer{b: b, p: p, owner: s.Name + ":" + s.Name}
	userMgr := bundle.Manager{Init: bundle.Systemd, User: s.Name}
	systemMgr := bundle.Manager{Init: bundle.Systemd}

	// dhclient configures the service's macvlan; restic backs it up.
	b.Package("podman")
	if macvlan {
		b.Package("isc-dhcp-client")
	}
	if s.backsUp() {
		b.Package("restic")
	}
	b.User(bundle.User{Name: s.Name, UID: s.UID, GID: s.UID, Home: p.Home, Shell: "/bin/bash", Linger: true})
	// The home holds files with secrets, readable by anyone who can reach
	// them, so only the user enters it. Containers don't need to: the runtime
	// sets up their bind mounts as the user.
	b.Dir(bundle.Dir{Path: p.Home, Owner: r.owner, Mode: 0o700})
	for _, d := range []string{
		p.Config,
		p.Config + "/systemd",
		p.SystemdDir,
		p.Config + "/containers",
		p.QuadletDir,
		p.SystemdDir + "/podman-auto-update.timer.d",
		p.SystemdDir + "/podman-auto-update.service.d",
	} {
		b.Dir(bundle.Dir{Path: d, Owner: r.owner, Mode: 0o755})
	}

	if macvlan {
		// The network namespace, held by the user's manager.
		r.template(p.SystemdDir+"/netns-"+s.Name+".service", "netns.service.tmpl", "", &userMgr)
		r.template(p.SystemdDir+"/"+p.ReadyPath, "network-ready.path.tmpl", "", &userMgr)
		r.template(p.SystemdDir+"/"+p.ReadyService, "network-ready.service.tmpl", "", &userMgr)

		// Its macvlan and DHCP client, run by the system manager.
		r.system("/etc/systemd/system/"+p.NetworkService, "network.service.tmpl", p.NetworkService, &systemMgr)
		r.system("/etc/systemd/system/"+p.DHCPService, "dhcp.service.tmpl", p.DHCPService, &systemMgr)
		// Its credentials, decrypted before the namespace is marked ready, so
		// the pod never starts without them.
		if len(p.Credentials) > 0 {
			r.system("/etc/systemd/system/"+p.CredentialsService, "credentials.service.tmpl", "", &systemMgr)
		}
		r.system("/etc/systemd/system/"+s.Name+"-netns-bind.service", "netns-bind.service.tmpl", "", &systemMgr)
	}
	if s.WireGuard != nil {
		s.renderWireGuard(&r, &systemMgr)
	}
	if s.backsUp() {
		// The repository's environment, which systemd reads as root for the
		// backup and restore units. Its password is the service's own.
		b.File(bundle.File{Path: p.ResticEnv, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
			bundle.Text("RESTIC_REPOSITORY=" + p.Repository + "\nRESTIC_PASSWORD="),
			{Secret: s.Backup.Password.HMAC(s.Name)},
			bundle.Text("\n"),
		}})
		r.system("/etc/systemd/system/"+BackupUnit(s.Name).Name, "backup.service.tmpl", "", &systemMgr)
		r.system("/etc/systemd/system/"+s.Name+"-backup.timer", "backup.timer.tmpl", "", &systemMgr)
		s.renderRestore(&r, &systemMgr)
		if s.Backup.Offsite != nil {
			s.renderOffsite(&r, &systemMgr)
		}
	}

	// Files for the containers, then the pod and its containers.
	fileDirs := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		f := s.Files[name]
		parts, err := f.parts()
		if err != nil {
			return fmt.Errorf("%s: file %s: %w", s.Name, name, err)
		}
		if dir, _, ok := strings.Cut(name, "/"); ok && !fileDirs[dir] {
			fileDirs[dir] = true
			b.Dir(bundle.Dir{Path: p.Config + "/" + dir, Owner: r.owner, Mode: 0o755})
		}
		unit := p.Pod
		if f.NoRestart {
			unit = ""
		}
		mode := bundle.Mode(0o644)
		if f.Executable {
			mode = 0o755
		}
		b.File(bundle.File{Path: p.Config + "/" + name, Owner: r.owner, Mode: mode, Unit: unit, Parts: parts})
	}
	for _, name := range slices.Sorted(maps.Keys(s.Secrets)) {
		// The fetch unit writes derived secrets; see renderFetch.
		if s.Secrets[name].derived() {
			continue
		}
		parts, err := s.Secrets[name].parts()
		if err != nil {
			return fmt.Errorf("%s: secret %s: %w", s.Name, name, err)
		}
		b.Secret(bundle.PodmanSecret{User: s.Name, Name: name, Unit: p.Pod, Parts: parts})
	}
	if a := s.AppArmor; a != nil {
		b.File(bundle.File{
			Path: "/etc/apparmor.d/local/" + a.Profile, Owner: modules.RootOwner, Mode: 0o644, Unit: p.Pod,
			Trigger: []string{"apparmor_parser", "-r", "/etc/apparmor.d/" + a.Profile},
			Parts:   []bundle.Part{bundle.Text(a.Local)},
		})
	}
	if err := s.renderPod(&r, &userMgr); err != nil {
		return err
	}

	r.template(p.SystemdDir+"/podman-auto-update.timer.d/schedule.conf", "auto-update.conf.tmpl", "podman-auto-update.timer", &userMgr)
	r.template(p.SystemdDir+"/podman-auto-update.service.d/retry.conf", "auto-update-retry.conf.tmpl", "", &userMgr)
	if r.err != nil {
		return r.err
	}

	var units []bundle.Unit
	if macvlan {
		units = append(units, []bundle.Unit{
			{Manager: userMgr, Name: "netns-" + s.Name + ".service", OnChange: bundle.Start, Enable: true},
			{Manager: userMgr, Name: p.ReadyPath, OnChange: bundle.Start, Enable: true},
			{Manager: systemMgr, Name: p.NetworkService, OnChange: bundle.Restart, Enable: true},
			{Manager: systemMgr, Name: p.DHCPService, OnChange: bundle.Restart, Enable: true},
		}...)
		if len(p.Credentials) > 0 {
			units = append(units, bundle.Unit{Manager: systemMgr, Name: p.CredentialsService, OnChange: bundle.Restart, Enable: true})
		}
		// Fails until the holder and DHCP are up; the ready path waits for it.
		units = append(units, bundle.Unit{Manager: systemMgr, Name: s.Name + "-netns-bind.service", OnChange: bundle.Start, Enable: true, IgnoreFailure: true})
	}
	if s.backsUp() {
		units = append(units, bundle.Unit{Manager: systemMgr, Name: s.Name + "-backup.timer", OnChange: bundle.Start, Enable: true})
	}
	units = append(units, []bundle.Unit{
		// Quadlet generates the pod's unit; its [Install] section enables it.
		{Manager: userMgr, Name: p.Pod, OnChange: bundle.Restart, Main: true},
		{Manager: userMgr, Name: "podman-auto-update.timer", OnChange: bundle.Restart, Enable: true},
	}...)
	for _, c := range r.containers {
		units = append(units, bundle.Unit{Manager: userMgr, Name: c, OnChange: bundle.Restart, PartOf: p.Pod})
	}
	if s.backsUp() && s.Backup.Offsite != nil {
		units = append(units, bundle.Unit{Manager: systemMgr, Name: s.Name + "-offsite.timer", OnChange: bundle.Start, Enable: true})
	}
	if s.WireGuard != nil {
		units = append(units, bundle.Unit{Manager: systemMgr, Name: wireGuardUnit(s.Name), OnChange: bundle.Restart, Enable: true})
	}
	for _, u := range units {
		b.Unit(u)
	}
	return nil
}

func (s *Service) renderPod(r *renderer, userMgr *bundle.Manager) error {
	p := r.p
	// A container's file restarts its own unit, within the running pod; the
	// pod's and the volumes' restart the pod.
	quadlet := func(file string, u unit) {
		unit := p.Pod
		if name, ok := strings.CutSuffix(file, ".container"); ok {
			unit = name + ".service"
			r.containers = append(r.containers, unit)
		}
		r.file(p.QuadletDir+"/"+file, r.owner, u.String(), unit, userMgr)
	}

	names := s.containerNames()
	volumes := s.namedVolumes()
	for _, v := range volumes {
		quadlet(s.Name+"-"+v+".volume", volumeUnit(s.Name+"-"+v))
	}
	if err := s.renderNoBackup(r, volumes); err != nil {
		return err
	}

	// Quadlet stops a pod once its last container exits, which stops the
	// containers' units rather than letting Restart= bring them back: a
	// service with a single container would stay down. PodmanArgs= follows
	// quadlet's own --exit-policy, so it wins on any podman, unlike the
	// ExitPolicy= key, which older quadlets reject.
	//
	// Without a network, the pod is on podman's default, publishing its
	// ports on the host's address.
	var pod, podUnit []kv
	switch {
	case s.Net.Macvlan != nil:
		pod = append(pod, kv{"Network", "ns:" + p.NetNS})
		podUnit = []kv{{"Requires", p.ReadyService}, {"After", p.ReadyService}}
	case s.Net.Host != nil:
		pod = append(pod, kv{"Network", "host"})
	}
	pod = append(pod, kv{"PodName", s.Name}, kv{"PodmanArgs", "--exit-policy=continue"})
	for _, port := range s.Ports {
		pod = append(pod, kv{"PublishPort", fmt.Sprintf("%d:%d", port, port)})
	}
	// Callees resolve to the loopback their tunnels listen on.
	for _, callee := range slices.Sorted(maps.Keys(s.Calls)) {
		pod = append(pod, kv{"AddHost", callee + ":127.0.0.1"})
	}

	// Each container's podman secrets and env files of derived secrets, and
	// the files the fetch unit writes for them all.
	podmanSecrets := map[string][]string{}
	envFiles := map[string][]string{}
	fetches := map[string]fetchFile{}
	for _, n := range names {
		c := s.Containers[n]
		if err := s.checkContainer(n, c); err != nil {
			return err
		}
		for _, line := range c.Secrets {
			name, _, _ := strings.Cut(line, ",")
			secret := s.Secrets[name]
			if !secret.derived() {
				podmanSecrets[n] = append(podmanSecrets[n], line)
				continue
			}
			f, err := derivedEnvFile(line)
			if err != nil {
				return fmt.Errorf("%s: container %s: %w", s.Name, n, err)
			}
			if f.Parts, err = secret.fetchParts(); err != nil {
				return fmt.Errorf("%s: secret %s: %w", s.Name, name, err)
			}
			fetches[f.Name] = f
			envFiles[n] = append(envFiles[n], s.secretsDir()+"/"+f.Name)
		}
	}
	if len(fetches) > 0 {
		if err := s.renderFetch(r, quadlet, fetches); err != nil {
			return err
		}
		fetch := s.Name + "-secrets.service"
		podUnit = append(podUnit, kv{"Requires", fetch}, kv{"After", fetch})
	}
	quadlet(s.Name+".pod", unit{
		unit:     podUnit,
		section:  "Pod",
		main:     pod,
		wantedBy: "default.target",
	})

	for _, n := range names {
		c := s.Containers[n]
		var vols []string
		for _, v := range c.Volumes {
			source, ro := strings.CutSuffix(v.Value, ":ro")
			var opts []string
			if ro {
				opts = append(opts, "ro")
			}
			if c.Relabel {
				opts = append(opts, "z")
			}
			line := s.volumeSource(p, source) + ":" + v.Key
			if len(opts) > 0 {
				line += ":" + strings.Join(opts, ",")
			}
			vols = append(vols, line)
		}
		for _, name := range slices.Sorted(maps.Keys(s.Credentials)) {
			if cred := s.Credentials[name]; cred.Container == n {
				line := p.CredentialsDir + "/" + name + ":" + cred.Path + ":ro"
				if c.Relabel {
					line += ",z"
				}
				vols = append(vols, line)
			}
		}
		var env []string
		for _, e := range c.Env {
			env = append(env, quoteEnv(e.Key+"="+e.Value))
		}
		// The agent's directory, like the ghostunnel sidecars': not
		// relabeled.
		if c.WorkloadAPI {
			vols = append(vols, spire.SocketDir+":"+spire.SocketDir+":ro")
			env = append(env, "SPIFFE_ENDPOINT_SOCKET=unix://"+spire.SocketDir+"/api.sock")
		}
		// Written by ExecStartPre=, before podman creates the container, so
		// the mount's source exists, and fresh each start.
		svid := s.svidFile(n)
		if c.JWTSVID != nil {
			vols = append(vols, svid+":"+c.JWTSVID.Path+":ro")
		}
		spec := containerSpec{
			image:           c.Image,
			addCapability:   c.Caps.Add,
			addDevice:       c.Devices,
			autoUpdate:      c.AutoUpdate,
			containerName:   s.Name + "-" + n,
			dropCapability:  c.Caps.Drop,
			entrypoint:      c.Entrypoint,
			environment:     env,
			environmentFile: envFiles[n],
			exec:            c.Exec,
			group:           c.Group,
			health:          c.Health,
			mount:           c.Mounts,
			noNewPrivileges: c.NoNewPrivileges,
			notify:          c.Notify,
			oneshot:         c.Oneshot,
			pod:             s.Name + ".pod",
			secret:          podmanSecrets[n],
			stopTimeout:     c.StopTimeout,
			sysctl:          c.Sysctls,
			user:            c.User,
			volume:          vols,
		}
		u := s.containerUnit(spec)
		if c.JWTSVID != nil {
			u.service = append(u.service, kv{"ExecStartPre", spire.JWTSVID + " " + c.JWTSVID.Audience + " " + svid})
		}
		units := func(key string, containers []string) {
			for _, d := range containers {
				u.unit = append(u.unit, kv{key, s.Name + "-" + d + ".service"})
			}
		}
		units("Requires", c.Requires)
		units("BindsTo", c.BindsTo)
		units("Upholds", c.Upholds)
		units("After", c.After)
		if c.ReloadSignal != "" {
			u.service = append(u.service, kv{"ExecReload", "/usr/bin/podman kill --signal " + c.ReloadSignal + " " + spec.containerName})
		}
		// Queued with --no-block: a container ordered after this one waits
		// for ExecStartPost=, which would wait for its reload. "-" ignores
		// the error for one that isn't running.
		for _, d := range c.Reloads {
			u.service = append(u.service, kv{"ExecStartPost", "-/usr/bin/systemctl --user --no-block reload " + s.Name + "-" + d + ".service"})
		}
		if c.StartTimeout != "" {
			u.service = append(u.service, kv{"TimeoutStartSec", c.StartTimeout})
		}
		quadlet(fmt.Sprintf("%s-%s.container", s.Name, n), u)
	}

	if s.HTTPS != nil {
		// Caddy answers its certificates' challenges through cloudflare-sts,
		// or Cloudflare's API with a token.
		if a := s.HTTPS.ACME; a.DNS == nil && a.Internal == nil {
			return fmt.Errorf("%s: https.acme sets neither dns nor internal", s.Name)
		}
		var sts *CloudflareSTS
		if d := s.HTTPS.ACME.DNS; d != nil && d.CloudflareSTS != nil {
			var err error
			if sts, err = s.cloudflareSTS(); err != nil {
				return err
			}
		}
		r.caddy(s.HTTPS, s.MTLS, sts)
		var secrets []string
		env := []string{"XDG_DATA_HOME=/data"}
		vols := []string{
			p.Config + "/Caddyfile.proxy:/etc/caddy/Caddyfile.proxy:ro,z",
			s.Name + "-caddy.volume:/data:z",
		}
		if s.Spiffe != nil {
			// The Workload API, as a container's workloadAPI gives it, for
			// cloudflare-sts and a client assertion.
			env = append(env, "SPIFFE_ENDPOINT_SOCKET=unix://"+spire.SocketDir+"/api.sock")
			vols = append(vols, spire.SocketDir+":"+spire.SocketDir+":ro")
		}
		if d := s.HTTPS.ACME.DNS; d != nil && d.Cloudflare != nil {
			token := s.Name + "-caddy-cloudflare"
			r.b.Secret(bundle.PodmanSecret{User: s.Name, Name: token, Unit: p.Pod, Parts: []bundle.Part{{Secret: d.Cloudflare.Token.Bundle()}}})
			secrets = append(secrets, token+",type=env,target=CLOUDFLARE_API_TOKEN")
		}
		if a := s.HTTPS.Auth; a != nil {
			switch {
			case a.ClientSecret != nil:
				oidc := s.Name + "-caddy-oidc"
				r.b.Secret(bundle.PodmanSecret{User: s.Name, Name: oidc, Unit: p.Pod, Parts: []bundle.Part{{Secret: a.ClientSecret.Bundle()}}})
				secrets = append(secrets, oidc+",type=env,target=CADDY_OIDC_CLIENT_SECRET")
			case a.ClientAssertion != "":
				// Signed with the JWT-SVIDs Caddy already fetches.
			default:
				return fmt.Errorf("%s: https.auth sets neither clientSecret nor clientAssertion", s.Name)
			}
		}
		quadlet(s.Name+"-caddy.volume", volumeUnit(s.Name+"-caddy"))
		quadlet(s.Name+"-proxy.container", s.containerUnit(containerSpec{
			image:          s.Sidecars.Caddy,
			addCapability:  []string{"NET_BIND_SERVICE"},
			autoUpdate:     "registry",
			containerName:  s.Name + "-proxy",
			dropCapability: []string{"ALL"},
			environment:    env,
			exec:           "--config /etc/caddy/Caddyfile.proxy",
			group:          "10001",
			pod:            s.Name + ".pod",
			secret:         secrets,
			user:           "10001",
			volume:         vols,
		}))
		if t := s.HTTPS.Tunnel; t != nil {
			if _, ok := s.Containers["cloudflared"]; ok {
				return fmt.Errorf("%s: container cloudflared has the name of the tunnel's sidecar", s.Name)
			}
			if t.Token != nil {
				token := s.Name + "-tunnel-token"
				r.b.Secret(bundle.PodmanSecret{User: s.Name, Name: token, Unit: p.Pod, Parts: []bundle.Part{{Secret: t.Token.Bundle()}}})
				quadlet(s.Name+"-cloudflared.container", s.containerUnit(containerSpec{
					image:           s.Sidecars.Cloudflared,
					autoUpdate:      "registry",
					containerName:   s.Name + "-cloudflared",
					dropCapability:  []string{"ALL"},
					exec:            "tunnel --no-autoupdate run",
					group:           "10001",
					noNewPrivileges: true,
					pod:             s.Name + ".pod",
					secret:          []string{token + ",type=env,target=TUNNEL_TOKEN"},
					user:            "10001",
				}))
			} else {
				sts, err := s.cloudflareSTS()
				if err != nil {
					return err
				}
				text, err := cloudflaredConfig(s.HTTPS.Domains)
				if err != nil {
					return err
				}
				r.file(p.Config+"/cloudflared.yml", r.owner, text, s.Name+"-cloudflared.service", nil)
				// The credentials live on a tmpfs of the container's own,
				// owned by its user.
				spec := s.workloadSidecar("cloudflared", s.Sidecars.CloudflaredSVID, sts.SPIFFEID+":tunnel")
				spec.environment = append(spec.environment,
					"CREDENTIALS_FILE=/run/cloudflared/credentials.json",
					"CLOUDFLARED_CONFIG=/etc/cloudflared/config.yml")
				spec.mount = []string{"type=tmpfs,destination=/run/cloudflared,tmpfs-mode=0700,U=true"}
				spec.volume = append(spec.volume, p.Config+"/cloudflared.yml:/etc/cloudflared/config.yml:ro,z")
				quadlet(s.Name+"-cloudflared.container", s.containerUnit(spec))
			}
		}
	}

	if s.Tailnet != nil {
		if err := s.renderTailnet(r, quadlet); err != nil {
			return err
		}
	}

	if s.SMTP != nil {
		if _, ok := s.Containers["smtp"]; ok {
			return fmt.Errorf("%s: container smtp has the name of the SMTP relay", s.Name)
		}
		sts, err := s.cloudflareSTS()
		if err != nil {
			return err
		}
		spec := s.workloadSidecar("smtp", s.Sidecars.SMTPRelay, sts.SPIFFEID+":email")
		quadlet(s.Name+"-smtp.container", s.containerUnit(spec))
	}

	tunnels, err := s.tunnels()
	if err != nil {
		return err
	}
	for _, t := range tunnels {
		quadlet(t.containerName+".container", s.containerUnit(t))
	}
	return nil
}

// tunnels returns the ghostunnel sidecars: a server if the service accepts
// mTLS, forwarding to its app on 127.0.0.1, one more for each caller limited
// to get, forwarding to the Caddy sidecar, and a client listening on
// 127.0.0.1 for each service it calls.
func (s *Service) tunnels() ([]containerSpec, error) {
	if err := s.checkTunnels(); err != nil {
		return nil, err
	}
	var specs []containerSpec
	if m := s.MTLS; m != nil {
		if allow := m.allow(); len(allow) > 0 {
			specs = append(specs, s.tunnel("mtls", serverArgs(m.Port, m.Target, allow)))
		}
		for i, c := range m.limited() {
			specs = append(specs, s.tunnel("mtls-"+c, serverArgs(m.Callers[c].Port, getPort+i, []string{m.Callers[c].ID})))
		}
	}
	for _, callee := range slices.Sorted(maps.Keys(s.Calls)) {
		c := s.Calls[callee]
		specs = append(specs, s.tunnel("mtls-"+callee, []string{"client",
			"--listen", fmt.Sprintf("127.0.0.1:%d", c.LocalPort),
			"--target", c.Address,
			"--verify-uri", c.SPIFFEID}))
	}
	return specs, nil
}

// serverArgs returns the arguments of a ghostunnel server listening on port
// and forwarding to target on 127.0.0.1, for the SPIFFE IDs in allow.
func serverArgs(port, target int, allow []string) []string {
	args := []string{"server",
		"--listen", fmt.Sprintf("0.0.0.0:%d", port),
		"--target", fmt.Sprintf("127.0.0.1:%d", target)}
	for _, id := range allow {
		args = append(args, "--allow-uri", id)
	}
	return args
}

// tunnel returns a ghostunnel sidecar running args. It obtains the service's
// SVID from the host's SPIRE agent, through the socket's directory mounted
// read-only and not relabeled: the agent's, not the service's.
func (s *Service) tunnel(name string, args []string) containerSpec {
	args = append(args, "--use-workload-api-addr", "unix://"+spire.SocketDir+"/api.sock")
	return containerSpec{
		image:           s.Sidecars.Ghostunnel,
		autoUpdate:      "registry",
		containerName:   s.Name + "-" + name,
		dropCapability:  []string{"ALL"},
		exec:            strings.Join(args, " "),
		group:           "10001",
		noNewPrivileges: true,
		pod:             s.Name + ".pod",
		// ghostunnel exits when it can't resolve its target, so it retries
		// slower than systemd's start limit, 5 starts in 10s, until it can.
		restartSec: "5s",
		user:       "10001",
		volume:     []string{spire.SocketDir + ":" + spire.SocketDir + ":ro"},
	}
}

// cloudflareSTS returns the broker the service's sidecars act through, which
// needs spiffe.
func (s *Service) cloudflareSTS() (*CloudflareSTS, error) {
	if s.CloudflareSTS == nil {
		return nil, fmt.Errorf("%s: sets no cloudflareSTS, which its https, tunnel or smtp acts through", s.Name)
	}
	if s.Spiffe == nil {
		return nil, fmt.Errorf("%s: sets no spiffe, which its https, tunnel or smtp acts through cloudflare-sts with", s.Name)
	}
	return s.CloudflareSTS, nil
}

// workloadSidecar returns a sidecar running image, acting through
// cloudflare-sts as profile with the service's JWT-SVIDs, which it fetches
// from the host's SPIRE agent, through the socket's directory mounted
// read-only and not relabeled.
func (s *Service) workloadSidecar(name, image, profile string) containerSpec {
	return containerSpec{
		image:          image,
		autoUpdate:     "registry",
		containerName:  s.Name + "-" + name,
		dropCapability: []string{"ALL"},
		environment: []string{
			"BROKER_URL=" + s.CloudflareSTS.URL,
			quoteEnv("PROFILE=" + profile),
			"SPIFFE_ENDPOINT_SOCKET=unix://" + spire.SocketDir + "/api.sock",
		},
		group:           "10001",
		noNewPrivileges: true,
		pod:             s.Name + ".pod",
		// It exits when the broker refuses it, so it retries slower than
		// systemd's start limit, 5 starts in 10s.
		restartSec: "5s",
		user:       "10001",
		volume:     []string{spire.SocketDir + ":" + spire.SocketDir + ":ro"},
	}
}

// cloudflaredConfig returns the config of a locally-managed tunnel's
// cloudflared: each of domains to the Caddy sidecar, which serves it with its
// certificate, and a 404 for anything else.
func cloudflaredConfig(domains []string) (string, error) {
	type originRequest struct {
		OriginServerName string `json:"originServerName"`
	}
	type rule struct {
		Hostname      string         `json:"hostname,omitempty"`
		Service       string         `json:"service"`
		OriginRequest *originRequest `json:"originRequest,omitempty"`
	}
	var ingress []rule
	for _, d := range domains {
		ingress = append(ingress, rule{Hostname: d, Service: "https://localhost:443", OriginRequest: &originRequest{d}})
	}
	ingress = append(ingress, rule{Service: "http_status:404"})
	b, err := json.MarshalIndent(map[string]any{"ingress": ingress}, "", "  ")
	if err != nil {
		return "", err
	}
	// YAML is a superset of JSON.
	return string(b) + "\n", nil
}

// secretsDir holds the env files of the service's derived secrets, on tmpfs.
func (s *Service) secretsDir() string {
	return fmt.Sprintf("/run/user/%d/secrets", s.UID)
}

// svidFile is where a container setting jwtSVID has its JWT-SVID written, on
// tmpfs.
func (s *Service) svidFile(container string) string {
	return fmt.Sprintf("/run/user/%d/svids/%s.jwt", s.UID, container)
}

// derivedEnvFile returns the env file a container listing a derived secret
// as line reads: <NAME>.env setting NAME, or, with target=TARGET,
// <NAME>-<TARGET>.env setting TARGET. Its parts are left to fill.
func derivedEnvFile(line string) (fetchFile, error) {
	name, opts, _ := strings.Cut(line, ",")
	var typ, target string
	for o := range strings.SplitSeq(opts, ",") {
		k, v, _ := strings.Cut(o, "=")
		switch k {
		case "":
			// A line without options.
		case "type":
			typ = v
		case "target":
			target = v
		default:
			return fetchFile{}, fmt.Errorf("derived secret %s: option %q: only type and target apply", name, o)
		}
	}
	if typ != "env" {
		return fetchFile{}, fmt.Errorf("derived secret %s: list it with type=env, the only type it has", name)
	}
	if target == "" {
		return fetchFile{Name: name + ".env", Variable: name}, nil
	}
	return fetchFile{Name: name + "-" + target + ".env", Variable: target}, nil
}

// renderFetch renders the oneshot unit fetching the service's derived
// secrets into env files before the pod starts, and the settings it reads.
// It runs outside the pod, in the host's network namespace: the key broker
// accepts only the hosts' addresses. The service's user manager runs it, so
// the agent attests it as the service. As the container's root, which is the
// service's uid, it writes files the service's containers read. It's part of
// the pod: restarting the pod fetches them again.
func (s *Service) renderFetch(r *renderer, quadlet func(string, unit), files map[string]fetchFile) error {
	if s.Keybroker == nil {
		return fmt.Errorf("%s: derived secrets need keybroker", s.Name)
	}
	if s.Spiffe == nil {
		return fmt.Errorf("%s: derived secrets need spiffe", s.Name)
	}
	list := slices.SortedFunc(maps.Values(files), func(a, b fetchFile) int {
		return strings.Compare(a.Name, b.Name)
	})
	js, err := json.Marshal(list)
	if err != nil {
		return err
	}
	// An env file, which podman reads without unquoting, unlike the JSON in
	// an Environment= line.
	settings := r.p.Config + "/keybroker.env"
	r.file(settings, r.owner, strings.Join([]string{
		"SPIFFE_ENDPOINT_SOCKET=unix://" + spire.SocketDir + "/api.sock",
		"BROKER_URL=" + s.Keybroker.URL,
		"BROKER_ID=" + s.Keybroker.SPIFFEID,
		"DIR=/secrets",
		"FILES=" + string(js),
	}, "\n")+"\n", r.p.Pod, nil)

	u := s.containerUnit(containerSpec{
		image: s.Sidecars.Keybroker,
		// Auto-updating it would restart the pod, which requires it: each
		// start pulls a newer image instead.
		autoUpdate:      "off",
		pull:            "newer",
		containerName:   s.Name + "-secrets",
		dropCapability:  []string{"ALL"},
		environmentFile: []string{settings},
		exec:            "fetch",
		group:           "0",
		network:         "host",
		noNewPrivileges: true,
		oneshot:         true,
		user:            "0",
		volume: []string{
			spire.SocketDir + ":" + spire.SocketDir + ":ro",
			s.secretsDir() + ":/secrets",
		},
	})
	u.unit = []kv{{"PartOf", r.p.Pod}}
	// The bind mount's source must exist. The fetch retries while the broker
	// is unreachable, until the timeout fails the pod's start.
	u.service = append(u.service,
		kv{"ExecStartPre", "/usr/bin/mkdir -p -m 0700 " + s.secretsDir()},
		kv{"TimeoutStartSec", "5min"})
	// The pod pulls it in.
	u.wantedBy = ""
	quadlet(s.Name+"-secrets.container", u)
	return nil
}

// checkLimited checks the i-th caller limited to get or requests: the Caddy
// sidecar serves it, through a sidecar and on a port of its own.
func (s *Service) checkLimited(name string, i int, claim func(int, string) error, sidecar func(string) error) error {
	c := s.MTLS.Callers[name]
	limit := c.limit()
	if len(c.Get) > 0 && len(c.Requests) > 0 {
		return fmt.Errorf("%s: mtls.callers.%s sets both get and requests", s.Name, name)
	}
	if s.HTTPS == nil {
		return fmt.Errorf("%s: mtls.callers.%s sets %s, which needs https, for the Caddy sidecar", s.Name, name, limit)
	}
	if c.Port == 0 {
		return fmt.Errorf("%s: mtls.callers.%s sets %s without a port", s.Name, name, limit)
	}
	if _, ok := s.Calls[name]; ok {
		return fmt.Errorf("%s: calls %s, which mtls.callers limits to %s: both sidecars would be mtls-%s", s.Name, name, limit, name)
	}
	if err := sidecar("mtls-" + name); err != nil {
		return err
	}
	if err := claim(c.Port, "mtls.callers."+name+".port"); err != nil {
		return err
	}
	return claim(getPort+i, "the Caddy sidecar's listener for "+name)
}

// checkTunnels checks that the ghostunnel sidecars have names and ports of
// their own: the pod's containers share its network namespace.
func (s *Service) checkTunnels() error {
	if s.MTLS == nil && len(s.Calls) == 0 {
		return nil
	}
	taken := map[int]string{}
	if h := s.HTTPS; h != nil {
		taken[80], taken[443], taken[2019] = "the Caddy sidecar", "the Caddy sidecar", "the Caddy sidecar"
		taken[h.Port] = "https.port"
		for _, r := range h.Routes {
			taken[r.Port] = "a route"
		}
	}
	claim := func(port int, what string) error {
		if other, ok := taken[port]; ok {
			return fmt.Errorf("%s: %s is port %d, which %s uses", s.Name, what, port, other)
		}
		taken[port] = what
		return nil
	}
	sidecar := func(name string) error {
		if _, ok := s.Containers[name]; ok {
			return fmt.Errorf("%s: container %s has the name of a ghostunnel sidecar", s.Name, name)
		}
		return nil
	}
	if m := s.MTLS; m != nil {
		if len(m.Callers) == 0 {
			return fmt.Errorf("%s: mtls allows no callers", s.Name)
		}
		for _, c := range slices.Sorted(maps.Keys(m.Callers)) {
			caller := m.Callers[c]
			if caller.Port != 0 && caller.limit() == "" {
				return fmt.Errorf("%s: mtls.callers.%s sets a port without get or requests", s.Name, c)
			}
			if caller.Target != 0 && caller.limit() == "" {
				return fmt.Errorf("%s: mtls.callers.%s sets a target without get or requests", s.Name, c)
			}
			if (len(caller.Query) > 0 || len(caller.DropHeaders) > 0) && len(caller.Requests) == 0 {
				return fmt.Errorf("%s: mtls.callers.%s sets query or dropHeaders without requests", s.Name, c)
			}
		}
		if len(m.allow()) > 0 {
			if m.Port == 0 {
				return fmt.Errorf("%s: mtls.port is unset, which callers without get or requests need", s.Name)
			}
			if m.Target == m.Port {
				return fmt.Errorf("%s: mtls forwards port %d to itself", s.Name, m.Port)
			}
			if err := sidecar("mtls"); err != nil {
				return err
			}
			if err := claim(m.Port, "mtls.port"); err != nil {
				return err
			}
		} else if m.Port != 0 {
			return fmt.Errorf("%s: mtls.port is set, but every caller sets get or requests", s.Name)
		}
		// The app listens on target, often https.port too.
		if _, ok := taken[m.Target]; !ok {
			taken[m.Target] = "mtls.target"
		}
		for _, c := range slices.Sorted(maps.Keys(m.Callers)) {
			if t := m.Callers[c].Target; t != 0 {
				if _, ok := taken[t]; !ok {
					taken[t] = "mtls.callers." + c + ".target"
				}
			}
		}
		for i, c := range m.limited() {
			if err := s.checkLimited(c, i, claim, sidecar); err != nil {
				return err
			}
		}
	}
	for _, callee := range slices.Sorted(maps.Keys(s.Calls)) {
		if err := sidecar("mtls-" + callee); err != nil {
			return err
		}
		if err := claim(s.Calls[callee].LocalPort, "calls."+callee+".localPort"); err != nil {
			return err
		}
	}
	return nil
}

// named reports whether a volume source is a named volume of the service.
func named(source string) bool {
	return !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, "~/")
}

// volumeSource returns what a Volume= line mounts for source.
func (s *Service) volumeSource(p paths, source string) string {
	switch {
	case strings.HasPrefix(source, "~/"):
		return p.Home + source[1:]
	case named(source):
		return s.Name + "-" + source + ".volume"
	}
	return source
}

func volumeUnit(name string) unit {
	return unit{section: "Volume", main: []kv{{"VolumeName", name}}, wantedBy: "default.target"}
}

// containerSpec holds the [Container] keys hl sets, rendered in the order
// podman-systemd.unit(5) documents them.
type containerSpec struct {
	image, autoUpdate, containerName, entrypoint, exec, group string
	notify, pod, user, restartSec, network, pull              string
	addCapability, addDevice, dropCapability, environment     []string
	environmentFile                                           []string
	mount, secret, sysctl, volume                             []string
	health                                                    *Health
	noNewPrivileges                                           bool
	oneshot                                                   bool
	stopTimeout                                               int
}

// containerUnit renders a container of the service, sidecars included, in
// the service's time zone.
func (s *Service) containerUnit(c containerSpec) unit {
	if s.TimeZone != "" {
		c.environment = append([]string{quoteEnv("TZ=" + s.TimeZone)}, c.environment...)
	}
	return containerUnit(c)
}

func containerUnit(c containerSpec) unit {
	var l lines
	l.add("Image", c.image)
	l.add("AddCapability", c.addCapability...)
	l.add("AddDevice", c.addDevice...)
	if c.autoUpdate != "off" {
		l.add("AutoUpdate", c.autoUpdate)
	}
	l.add("ContainerName", c.containerName)
	l.add("DropCapability", c.dropCapability...)
	l.add("Entrypoint", c.entrypoint)
	l.add("Environment", c.environment...)
	l.add("EnvironmentFile", c.environmentFile...)
	l.add("Exec", c.exec)
	l.add("Group", c.group)
	if h := c.health; h != nil {
		l.add("HealthCmd", h.Cmd)
		l.add("HealthInterval", h.Interval)
		if h.Retries > 0 {
			l.add("HealthRetries", strconv.Itoa(h.Retries))
		}
		l.add("HealthStartPeriod", h.StartPeriod)
		l.add("HealthTimeout", h.Timeout)
	}
	l.add("Mount", c.mount...)
	l.add("Network", c.network)
	if c.noNewPrivileges {
		l.add("NoNewPrivileges", "true")
	}
	l.add("Notify", c.notify)
	l.add("Pod", c.pod)
	// A registry image is pulled when the container starts if the registry has a
	// newer one, rather than waiting for the auto-update timer; podman starts
	// the local image when the registry can't be reached.
	pull := c.pull
	if c.autoUpdate == "registry" {
		pull = "newer"
	}
	l.add("Pull", pull)
	l.add("Secret", c.secret...)
	if c.stopTimeout > 0 {
		l.add("StopTimeout", strconv.Itoa(c.stopTimeout))
	}
	l.add("Sysctl", c.sysctl...)
	l.add("User", c.user)
	l.add("Volume", c.volume...)
	service := []kv{{"Restart", "always"}}
	if c.restartSec != "" {
		service = append(service, kv{"RestartSec", c.restartSec})
	}
	if c.oneshot {
		// Done once it exits successfully, until the pod stops.
		service = []kv{{"Type", "oneshot"}, {"RemainAfterExit", "yes"}}
	}
	return unit{
		section:  "Container",
		main:     l,
		service:  service,
		wantedBy: "default.target",
	}
}

// renderer adds files, keeping the first error.
type renderer struct {
	b     *modules.Builder
	p     paths
	owner string
	// containers are the units of the pod's containers.
	containers []string
	err        error
}

// fail keeps err unless the renderer already failed.
func (r *renderer) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *renderer) file(path, owner, text, unit string, reloads *bundle.Manager, parts ...bundle.Part) {
	if len(parts) == 0 {
		parts = []bundle.Part{bundle.Text(text)}
	}
	r.b.File(bundle.File{Path: path, Owner: owner, Mode: 0o644, Unit: unit, Reloads: reloads, Parts: parts})
}

func (r *renderer) template(path, name, unit string, reloads *bundle.Manager) {
	r.templateAs(path, name, r.owner, unit, reloads)
}

func (r *renderer) system(path, name, unit string, reloads *bundle.Manager) {
	r.templateAs(path, name, modules.RootOwner, unit, reloads)
}

func (r *renderer) templateAs(path, name, owner, unit string, reloads *bundle.Manager) {
	text, err := modules.Render(tmpl, name, r.p)
	if err != nil {
		r.fail(err)
		return
	}
	r.file(path, owner, text, unit, reloads)
}

// secretParts renders text with secrets: mark stands for a secret while
// rendering, and parts splits the result around the marks.
type secretParts struct{ secrets []bundle.Secret }

func (s *secretParts) mark(sec bundle.Secret) string {
	s.secrets = append(s.secrets, sec)
	return fmt.Sprintf("\x00%d\x00", len(s.secrets)-1)
}

func (s *secretParts) parts(text string) []bundle.Part {
	var parts []bundle.Part
	for i, chunk := range strings.Split(text, "\x00") {
		if i%2 == 0 {
			parts = append(parts, bundle.Text(chunk))
			continue
		}
		n, _ := strconv.Atoi(chunk)
		parts = append(parts, bundle.Part{Secret: &s.secrets[n]})
	}
	return parts
}

// touchIconPaths are where browsers look for a site's icon when its pages
// don't name one.
var touchIconPaths = []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png"}

// caddyAuth is #Auth as the Caddyfile writes it.
type caddyAuth struct {
	Issuer, ClientID, CookieDomain string
	ClientAssertion                string
	Refresh                        bool
	TouchIcon, TouchIconPaths      string
	BypassPaths, BypassQuery       string
	BypassHeaders, SetHeaders      []caddyHeader
	Bypass                         bool
	// Paths, with the callback and the logout path, are the only ones
	// authenticated, when set.
	Paths string
	// Claims are forward_claim's arguments, the claim then the header.
	Claims []caddyHeader
	// LogoutPath signs the user out, when set.
	LogoutPath string
}

// callbackPath is where caddy-pocketid takes PocketID's redirect.
const callbackPath = "/auth/callback"

// caddyHeader is a header whose value is a secret's mark.
type caddyHeader struct{ Name, Value string }

func (r *renderer) caddy(h *HTTPS, m *MTLS, sts *CloudflareSTS) {
	var sp secretParts
	headers := func(m map[string]modules.Secret) []caddyHeader {
		var hs []caddyHeader
		for _, name := range slices.Sorted(maps.Keys(m)) {
			hs = append(hs, caddyHeader{name, sp.mark(*m[name].Bundle())})
		}
		return hs
	}
	var auth *caddyAuth
	if a := h.Auth; a != nil {
		var iconPaths string
		bypassPaths := a.BypassPaths
		if a.TouchIcon != "" {
			bypassPaths = append(slices.Clone(bypassPaths), touchIconPaths...)
			iconPaths = strings.Join(touchIconPaths, " ")
		}
		auth = &caddyAuth{
			Issuer:          a.Issuer,
			ClientID:        a.ClientID,
			ClientAssertion: a.ClientAssertion,
			CookieDomain:    a.CookieDomain,
			LogoutPath:      a.LogoutPath,
			Refresh:         a.Refresh,
			TouchIcon:       a.TouchIcon,
			TouchIconPaths:  iconPaths,
			BypassPaths:     strings.Join(bypassPaths, " "),
			BypassHeaders:   headers(a.BypassHeaders),
			SetHeaders:      headers(a.SetHeaders),
		}
		var query []string
		for _, q := range a.BypassQuery {
			query = append(query, q.Key+"="+q.Value)
		}
		auth.BypassQuery = strings.Join(query, " ")
		if len(a.Paths) > 0 {
			paths := append(slices.Clone(a.Paths), callbackPath)
			if a.LogoutPath != "" {
				paths = append(paths, a.LogoutPath)
			}
			auth.Paths = strings.Join(paths, " ")
		}
		for _, claim := range slices.Sorted(maps.Keys(a.ForwardClaims)) {
			auth.Claims = append(auth.Claims, caddyHeader{claim, a.ForwardClaims[claim]})
		}
		auth.Bypass = auth.Paths != "" || auth.BypassPaths != "" || auth.BypassQuery != "" || len(auth.BypassHeaders) > 0
	}
	if auth != nil && len(h.Routes) > 0 {
		r.fail(fmt.Errorf("%s: https.routes would bypass auth", r.p.Name))
		return
	}
	type route struct {
		Port  int
		Paths string
	}
	var routes []route
	for _, rt := range h.Routes {
		routes = append(routes, route{rt.Port, strings.Join(rt.Paths, " ")})
	}
	type limited struct {
		Caller         string
		Listen, Target int
		Get            []string
		// Allowed is a CEL expression matching the caller's requests, any of
		// them; #Request's patterns keep quotes out of it.
		Allowed string
		// Query replaces each request's query string when set, encoded.
		Query       string
		DropHeaders []string
	}
	var limits []limited
	if m != nil {
		for i, name := range m.limited() {
			c := m.Callers[name]
			var allowed []string
			for _, r := range c.Requests {
				allowed = append(allowed, fmt.Sprintf("(method('%s') && path('%s'))", r.Method, r.Path))
			}
			q := url.Values{}
			for k, v := range c.Query {
				q.Set(k, v)
			}
			limits = append(limits, limited{name, getPort + i, cmp.Or(c.Target, m.Target), c.Get, strings.Join(allowed, " || "), q.Encode(), c.DropHeaders})
		}
	}
	var writeIdle string
	if h.Caddy != nil {
		writeIdle = h.Caddy.WriteIdle
	}
	text, err := modules.Render(tmpl, "Caddyfile.proxy.tmpl", map[string]any{
		"Auth":      auth,
		"HTTP3":     h.HTTP3,
		"WriteIdle": writeIdle,
		"Tunnel":    h.Tunnel != nil,
		"Limited":   limits,
		"Domains":   strings.Join(h.Domains, ", "),
		"Port":      h.Port,
		"Routes":    routes,
		"Name":      r.p.Name,
		"ACME":      h.ACME,
		"STS":       sts,
	})
	if err != nil {
		r.fail(err)
		return
	}
	r.file(r.p.Config+"/Caddyfile.proxy", r.owner, "", r.p.Name+"-proxy.service", nil, sp.parts(text)...)
}

// checkNetwork checks that the service's options suit its network. On
// podman's default network or the host's, the pod has no namespace hl set
// up: what needs one, or a listener of its own on a low port, needs a
// macvlan. On a macvlan, every port is the service's own, and on the host's
// network every port is the host's: there is nothing to publish.
func (s *Service) checkNetwork() error {
	kind := "podman's default network"
	switch {
	case s.Network == "":
	case s.Net.Macvlan != nil:
		if len(s.Ports) > 0 {
			return fmt.Errorf("%s: ports are published on podman's default network; on network %s, every port is the service's own", s.Name, s.Network)
		}
		return nil
	case s.Net.Host != nil:
		if len(s.Ports) > 0 {
			return fmt.Errorf("%s: ports are published on podman's default network; on network %s, the host's, every port is the host's", s.Name, s.Network)
		}
		kind = "the host's network"
	default:
		return fmt.Errorf("%s: network %s has no kind", s.Name, s.Network)
	}
	for _, o := range []struct {
		name string
		set  bool
	}{
		{"https", s.HTTPS != nil},
		{"mtls", s.MTLS != nil},
		{"wireguard", s.WireGuard != nil},
		{"credentials", len(s.Credentials) > 0},
	} {
		if o.set {
			return fmt.Errorf("%s: %s needs a macvlan network, not %s", s.Name, o.name, kind)
		}
	}
	return nil
}

// checkContainer checks that a container's references name containers and
// secrets of the service.
func (s *Service) checkContainer(name string, c Container) error {
	for _, deps := range [][]string{c.Requires, c.BindsTo, c.Upholds, c.After, c.Reloads} {
		for _, d := range deps {
			if _, ok := s.Containers[d]; !ok || d == name {
				return fmt.Errorf("container %s depends on %q, which is not another container of %s", name, d, s.Name)
			}
		}
	}
	for _, d := range c.Reloads {
		if s.Containers[d].ReloadSignal == "" {
			return fmt.Errorf("container %s reloads %q, which sets no reloadSignal", name, d)
		}
	}
	// Podman's auto-update follows tags: a digest would pin it while it
	// seemed to update.
	if strings.Contains(c.Image, "@sha256:") && c.AutoUpdate != "off" {
		return fmt.Errorf("container %s pins its image by digest: set autoUpdate: \"off\"", name)
	}
	if c.WorkloadAPI && s.Spiffe == nil {
		return fmt.Errorf("container %s uses the Workload API, but %s sets no spiffe", name, s.Name)
	}
	if c.JWTSVID != nil && s.Spiffe == nil {
		return fmt.Errorf("container %s sets jwtSVID, but %s sets no spiffe", name, s.Name)
	}
	for _, line := range c.Secrets {
		secret, _, _ := strings.Cut(line, ",")
		if _, ok := s.Secrets[secret]; !ok {
			return fmt.Errorf("container %s uses secret %q, which is not in %s's secrets", name, secret, s.Name)
		}
	}
	return nil
}

func (s *Service) containerNames() []string {
	return slices.Sorted(maps.Keys(s.Containers))
}

// namedVolumes returns the service's named volumes, in the order the
// containers first mount them.
func (s *Service) namedVolumes() []string {
	var volumes []string
	seen := map[string]bool{}
	for _, n := range s.containerNames() {
		for _, v := range s.Containers[n].Volumes {
			source, _ := strings.CutSuffix(v.Value, ":ro")
			if named(source) && !seen[source] {
				seen[source] = true
				volumes = append(volumes, source)
			}
		}
	}
	return volumes
}

// BackupUnit returns the unit backing up a service's volumes and ~/.config.
func BackupUnit(name string) bundle.Unit {
	return bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: name + "-backup.service"}
}

// RestoreUnit returns the unit restoring a service's backed-up volumes from
// a restic snapshot, "latest" or an ID. A service without any has none.
func RestoreUnit(name, snapshot string) bundle.Unit {
	return bundle.Unit{Manager: bundle.Manager{Init: bundle.Systemd}, Name: name + "-restore@" + snapshot + ".service"}
}

// RestoreUnitFile is the path of the template of a service's restore units.
func RestoreUnitFile(name string) string {
	return "/etc/systemd/system/" + name + "-restore@.service"
}

// renderOffsite renders the daily copy of the service's repository to its
// folder of a Cloud Storage bucket. The repository's environment, root's
// alone, holds the password for both ends. Google's client runs gcp-svid for
// a JWT-SVID whenever it needs credentials, so they outlast the SVID's
// minutes, and none are written to disk; the configuration holds no secret.
func (s *Service) renderOffsite(r *renderer, systemMgr *bundle.Manager) {
	p, o := r.p, s.Backup.Offsite
	password := func() bundle.Part {
		return bundle.Part{Secret: s.Backup.Password.HMAC(s.Name)}
	}
	r.b.File(bundle.File{Path: p.OffsiteEnv, Owner: modules.RootOwner, Mode: 0o600, Parts: []bundle.Part{
		bundle.Text("RESTIC_REPOSITORY=gs:" + o.Bucket + ":/" + s.Name + "\nRESTIC_PASSWORD="),
		password(),
		bundle.Text("\nRESTIC_FROM_REPOSITORY=" + p.Repository + "\nRESTIC_FROM_PASSWORD="),
		password(),
		bundle.Text("\nGOOGLE_APPLICATION_CREDENTIALS=" + p.GCPCredentials +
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
		r.fail(err)
		return
	}
	r.file(p.GCPCredentials, modules.RootOwner, string(creds)+"\n", "", nil)
	r.system("/etc/systemd/system/"+s.Name+"-offsite.service", "offsite.service.tmpl", "", systemMgr)
	r.system("/etc/systemd/system/"+s.Name+"-offsite.timer", "offsite.timer.tmpl", "", systemMgr)
}

// renderRestore renders the restore unit template, for the volumes backups
// hold. Neither ~/.config, which hl writes on every apply, nor secrets, which
// come from 1Password, are restored.
func (s *Service) renderRestore(r *renderer, systemMgr *bundle.Manager) {
	var volumes []string
	for _, v := range s.namedVolumes() {
		if !slices.Contains(s.NoBackup, v) {
			volumes = append(volumes, s.Name+"-"+v)
		}
	}
	if s.HTTPS != nil {
		// The Caddy sidecar's certificates, so they aren't issued again.
		volumes = append(volumes, s.Name+"-caddy")
	}
	if s.Tailnet != nil {
		// The tailscale sidecar's node, so it keeps its name and needs no new
		// key.
		volumes = append(volumes, s.Name+"-tailscale")
	}
	if len(volumes) == 0 {
		return
	}
	data := struct {
		paths
		VolumeDir string
		Volumes   []string
	}{r.p, r.p.Home + "/.local/share/containers/storage/volumes", volumes}
	text, err := modules.Render(tmpl, "restore.service.tmpl", data)
	if err != nil {
		r.fail(err)
		return
	}
	r.file(RestoreUnitFile(s.Name), modules.RootOwner, text, "", systemMgr)
}

// renderNoBackup marks named volumes for restic to skip with a .nobackup
// file in their directory, which podman then reuses.
func (s *Service) renderNoBackup(r *renderer, volumes []string) error {
	for _, v := range s.NoBackup {
		if !slices.Contains(volumes, v) {
			return fmt.Errorf("noBackup names %q, which no container of %s mounts", v, s.Name)
		}
		dir := r.p.Home + "/.local/share/containers/storage/volumes/" + s.Name + "-" + v
		r.b.Dir(bundle.Dir{Path: dir, Owner: r.owner, Mode: 0o700})
		r.file(dir+"/.nobackup", r.owner, "", "", nil, bundle.Text(""))
	}
	return nil
}

// Matrix mirrors #Service.matrix. It renders nothing here: the schema adds
// its relay to the service's containers, and the STS to its calls.
type Matrix struct {
	Homeserver string `json:"homeserver"`
	STS        struct {
		Service  string `json:"service"`
		Audience string `json:"audience"`
	} `json:"sts"`
	AllowedUsers []string `json:"allowedUsers"`
	InboundURL   string   `json:"inboundURL,omitempty"`
}

// OIDCRelay mirrors #Service.oidcRelay. It renders nothing here: the schema
// adds its sidecar to the service's containers.
type OIDCRelay struct {
	Issuer string `json:"issuer"`
}

// credentialLines lists the service's credentials with the ids of the
// container reading each. They must be numeric: the host maps them onto the
// service's subordinate ids.
func (s *Service) credentialLines() ([]credentialLine, error) {
	var lines []credentialLine
	for _, name := range slices.Sorted(maps.Keys(s.Credentials)) {
		cred := s.Credentials[name]
		c, ok := s.Containers[cred.Container]
		if !ok {
			return nil, fmt.Errorf("%s: credential %s: no container %s", s.Name, name, cred.Container)
		}
		for _, id := range []string{c.User, c.Group} {
			if _, err := strconv.Atoi(id); err != nil {
				return nil, fmt.Errorf("%s: credential %s: container %s's user and group must be numeric, not %q", s.Name, name, cred.Container, id)
			}
		}
		lines = append(lines, credentialLine{Name: name, UID: c.User, GID: c.Group})
	}
	return lines, nil
}

// renderTailnet adds the tailscale sidecar serving the service on the
// tailnet, its volume holding the node, and the serve config proxying HTTPS
// to the service's port. containerboot fills in ${TS_CERT_DOMAIN}, the
// node's name on the tailnet.
func (s *Service) renderTailnet(r *renderer, quadlet func(string, unit)) error {
	p, t := r.p, s.Tailnet
	if _, ok := s.Containers["tailscale"]; ok {
		return fmt.Errorf("%s: container tailscale has the name of the tailnet's sidecar", s.Name)
	}
	key := s.Name + "-tailscale-authkey"
	r.b.Secret(bundle.PodmanSecret{User: s.Name, Name: key, Unit: p.Pod, Parts: []bundle.Part{{Secret: t.AuthKey.Bundle()}}})
	serve, err := json.MarshalIndent(map[string]any{
		"TCP": map[string]any{"443": map[string]bool{"HTTPS": true}},
		"Web": map[string]any{"${TS_CERT_DOMAIN}:443": map[string]any{
			"Handlers": map[string]any{"/": map[string]string{"Proxy": fmt.Sprintf("http://127.0.0.1:%d", t.Port)}},
		}},
	}, "", "  ")
	if err != nil {
		return err
	}
	r.file(p.Config+"/tailscale-serve.json", r.owner, string(serve)+"\n", s.Name+"-tailscale.service", nil)
	quadlet(s.Name+"-tailscale.volume", volumeUnit(s.Name+"-tailscale"))
	quadlet(s.Name+"-tailscale.container", s.containerUnit(containerSpec{
		image:          s.Sidecars.Tailscale,
		autoUpdate:     "registry",
		containerName:  s.Name + "-tailscale",
		dropCapability: []string{"ALL"},
		environment: []string{
			"TS_HOSTNAME=" + s.Name,
			"TS_STATE_DIR=/var/lib/tailscale",
			"TS_USERSPACE=true",
			"TS_AUTH_ONCE=true",
			"TS_SERVE_CONFIG=/config/serve.json",
		},
		noNewPrivileges: true,
		pod:             s.Name + ".pod",
		secret:          []string{key + ",type=env,target=TS_AUTHKEY"},
		volume: []string{
			s.Name + "-tailscale.volume:/var/lib/tailscale:z",
			p.Config + "/tailscale-serve.json:/config/serve.json:ro,z",
		},
	}))
	return nil
}
