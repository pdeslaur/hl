// Package bundle holds what a module builds for a host: the Bundle, its
// files, units, users and secrets, and the host's platform. It is hl's
// public API for modules, with modules and pod. It depends only on the
// standard library so the agent, which applies bundles, stays small.
package bundle

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// Init is a host's init system.
type Init string

const (
	InitD   Init = "initd"
	Systemd Init = "systemd"
)

// PackageManager installs a host's packages.
type PackageManager string

const (
	// Apt installs Debian packages with apt-get.
	Apt PackageManager = "apt"
	// Transactional installs openSUSE packages with transactional-update, into
	// a snapshot the host boots into next.
	Transactional PackageManager = "transactional"
)

// LSM is a Linux security module a host enforces.
type LSM string

const (
	AppArmor LSM = "apparmor"
	SELinux  LSM = "selinux"
	NoLSM    LSM = "none"
)

// InitDDir holds BusyBox init scripts. A script's presence enables it:
// init runs every S* script at boot.
const InitDDir = "/etc/init.d"

// Platform is what the agent needs to know about a host.
type Platform struct {
	// Arch is the GOARCH of the agent binary: "arm" (v7), "arm64" or "amd64".
	Arch string `json:"arch"`
	// StateDir holds the agent binary, its lock and the manifest.
	StateDir string `json:"stateDir"`
	Init     Init   `json:"init"`
	// Sudo runs the agent through sudo, for hosts reached as a regular user.
	Sudo bool `json:"sudo,omitempty"`
	// Packages installs the packages bundles need; empty on a host without a
	// package manager.
	Packages PackageManager `json:"packages,omitempty"`
	// LSM is the security module the host enforces, which modules adapt to:
	// "apparmor", "selinux" or "none". The agent ignores it.
	LSM LSM `json:"lsm"`
	// NetConfig configures the host's network: "netplan" or
	// "networkmanager"; empty where hl leaves it alone. The agent ignores it.
	NetConfig string `json:"netconfig,omitempty"`
}

// AgentLink is the path of the link to the installed agent, which hl points
// at each version it installs: units running the agent name it.
func (p Platform) AgentLink() string { return path.Join(p.StateDir, "bin", "hl-agent") }

// Bundle is everything hl installs on one host, with secrets and downloaded
// files as references. The compiler produces it without any I/O.
type Bundle struct {
	Host string `json:"host"`
	// Scope is "host" for the host layer, or the name of a service or workload.
	Scope    string   `json:"scope"`
	Platform Platform `json:"platform"`
	// Packages are named for the platform's package manager, which the agent
	// installs them with when missing; it never removes them.
	Packages []string       `json:"packages,omitempty"`
	Users    []User         `json:"users,omitempty"`
	Dirs     []Dir          `json:"dirs"`
	Files    []File         `json:"files"`
	Secrets  []PodmanSecret `json:"secrets,omitempty"`
	Units    []Unit         `json:"units"`
	// Requires are the programs the bundle needs, at a version, which the
	// agent checks before applying it.
	Requires []Requirement `json:"requires,omitempty"`
	// PublicKeys are private keys the host generates and keeps, whose public
	// halves the agent reports once applied, for hl to write to the spec.
	PublicKeys []PublicKey `json:"publicKeys,omitempty"`
}

// PublicKey is a private key a unit generates on the host, at Path, and the
// file under the spec, Name, such as wireguard/<name>.pub, that hl writes
// its public half to.
type PublicKey struct {
	Name string  `json:"name"`
	Kind KeyKind `json:"kind"`
	Path string  `json:"path"`
}

// KeyKind is how a public key derives from a private one.
type KeyKind string

// WireGuard is a key of wg genkey's: base64 of a Curve25519 private key.
const WireGuard KeyKind = "wireguard"

// Requirement is a program a bundle needs at MinVersion or later, as the
// first x.y.z its `--version` prints, such as podman 5.7.0. One a package
// of the bundle installs is checked once installed.
type Requirement struct {
	Program    string `json:"program"`
	MinVersion string `json:"minVersion"`
}

// PodmanSecret is a secret in a user's podman store, which containers mount or
// read as an environment variable. The user must be one of the bundle's. A
// changed value restarts Unit, since containers read it when they start.
type PodmanSecret struct {
	User string `json:"user"`
	Name string `json:"name"`
	Unit string `json:"unit,omitempty"`
	// Parts make up the value, as they do a file's contents.
	Parts []Part `json:"parts"`
}

// User is a Linux user with a group of the same name. The agent creates it
// when missing, and removes it only when its scope is purged, as hl remove
// --purge does.
type User struct {
	Name  string `json:"name"`
	UID   int    `json:"uid"`
	GID   int    `json:"gid"`
	Home  string `json:"home"`
	Shell string `json:"shell"`
	// Linger starts the user's systemd manager at boot.
	Linger bool `json:"linger,omitempty"`
}

// Dir is a directory with a fixed owner and mode. Missing parents are created
// with mode 0755.
type Dir struct {
	Path string `json:"path"`
	// Owner is "user:group".
	Owner string `json:"owner"`
	Mode  Mode   `json:"mode"`
}

// File is a file whose contents come from Parts or from an Artifact.
type File struct {
	Path  string `json:"path"`
	Owner string `json:"owner"`
	Mode  Mode   `json:"mode"`
	// Unit is acted on when the file changes; "" for none.
	Unit string `json:"unit,omitempty"`
	// Reloads is the systemd manager to daemon-reload when the file changes:
	// unit files, drop-ins and quadlet files.
	Reloads *Manager `json:"reloads,omitempty"`
	// Trigger is a command the agent runs as root, once, after the file's
	// contents change: e.g. apparmor_parser -r for a profile.
	Trigger []string `json:"trigger,omitempty"`
	// Interfaces are the VLAN interfaces the file defines. The agent deletes
	// those the file's last version defined and no file of the bundle does.
	Interfaces []string  `json:"interfaces,omitempty"`
	Parts      []Part    `json:"parts,omitempty"`
	Artifact   *Artifact `json:"artifact,omitempty"`
}

// Sensitive reports whether the file's contents include a secret.
func (f File) Sensitive() bool {
	for _, p := range f.Parts {
		if p.Secret != nil {
			return true
		}
	}
	return false
}

// Redacted returns the file's contents with each secret part replaced by
// REDACTED, for diffs of sensitive files.
func (f File) Redacted() string {
	var b strings.Builder
	for _, p := range f.Parts {
		if p.Secret != nil {
			b.WriteString("REDACTED")
		} else {
			b.WriteString(p.Text)
			b.Write(p.Data)
		}
	}
	return b.String()
}

// Part is literal text, literal bytes or a secret. Bytes travel in base64,
// since text that isn't UTF-8 wouldn't survive JSON.
type Part struct {
	Text   string  `json:"text,omitempty"`
	Data   []byte  `json:"data,omitempty"`
	Secret *Secret `json:"secret,omitempty"`
}

// Text returns a Part holding s.
func Text(s string) Part { return Part{Text: s} }

// Bytes returns a Part holding b.
func Bytes(b []byte) Part { return Part{Data: b} }

// Secret is a secret one of hl's providers resolves.
type Secret struct {
	// Provider names it: op for 1Password, env for hl's environment.
	Provider string `json:"provider"`
	// Ref is the provider's reference to it: a 1Password secret reference,
	// e.g. "op://Lab/Secrets/DNS01_PROXY_KEY", or a variable's name.
	Ref string `json:"ref"`
	// HMAC, when set, replaces the secret with hex(HMAC-SHA256(secret, HMAC)).
	HMAC string `json:"hmac,omitempty"`
	// Bcrypt, with HMAC, replaces the derived password with its bcrypt hash,
	// salted from the value of the HMAC field, not from the secret, so that the
	// same secret and HMAC always give the same hash.
	Bcrypt bool `json:"bcrypt,omitempty"`
	// Dotenv quotes the value, once derived, for lego's env file, and refuses
	// one the file can't hold, such as one with a line break.
	Dotenv bool `json:"dotenv,omitempty"`
}

// Artifact is a file downloaded when hl runs.
type Artifact struct {
	URL string `json:"url"`
	// SHA256 is the checksum of what URL serves.
	SHA256 string `json:"sha256"`
	// Extract is the path of the file inside a .tar.gz, or "" to use the
	// download as-is.
	Extract string `json:"extract,omitempty"`
}

// Manager runs units: BusyBox init, the systemd system manager, or a service
// user's systemd manager.
type Manager struct {
	Init Init `json:"init"`
	// User is "" for the system manager.
	User string `json:"user,omitempty"`
}

// OnChange is what happens to a unit when one of its files changed.
type OnChange string

const (
	Restart OnChange = "restart"
	// Start suits units whose start is idempotent and re-applies everything.
	Start OnChange = "start"
)

// Unit is started on every apply, and restarted or started again when its
// files changed. Once it leaves the bundle, it's stopped, and disabled if
// Enable is set. A system unit of systemd's that the bundle neither enables nor
// has a unit file for, a File with Reloads, is the distribution's: it's
// restarted instead, once its files are deleted.
type Unit struct {
	Manager Manager `json:"manager"`
	// Name includes the type suffix for systemd, e.g. "seerr-pod.service".
	Name     string   `json:"name"`
	OnChange OnChange `json:"onChange"`
	// Enable enables the unit at boot. Quadlet-generated units can't be
	// enabled; their [Install] section does it. Init scripts are enabled by
	// existing.
	Enable bool `json:"enable,omitempty"`
	// IgnoreFailure logs a failure to start the unit instead of failing.
	IgnoreFailure bool `json:"ignoreFailure,omitempty"`
	// Main marks what restarting the scope restarts, e.g. a service's pod.
	Main bool `json:"main,omitempty"`
	// PartOf is the unit that starts and restarts this one, e.g. the pod a
	// container runs in. This unit is restarted when its files changed,
	// unless PartOf is too, and never started on its own.
	PartOf string `json:"partOf,omitempty"`
}

// Mode is a permission mode that reads as octal in JSON.
type Mode fs.FileMode

// Perm returns m as an fs.FileMode.
func (m Mode) Perm() fs.FileMode { return fs.FileMode(m).Perm() }

func (m Mode) String() string { return fmt.Sprintf("%04o", uint32(m.Perm())) }

func (m Mode) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }

func (m *Mode) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return fmt.Errorf("mode %q: %w", s, err)
	}
	*m = Mode(v)
	return nil
}

// ExitReboot is hl-agent apply's exit status when it installed packages into
// a snapshot the host boots into next, and stopped there: the apply goes on
// once the host reboots.
const ExitReboot = 75

// ExitLocked is hl-agent's exit status when it did nothing, as another
// hl-agent holds the host's lock.
const ExitLocked = 76
