// Package wire is hl-agent's protocol: a bundle's resolved form sent to
// the agent, with its blobs, the manifest the agent keeps, and the agent's
// reports and statuses. It depends only on the standard library and
// bundle, so the agent stays small.
package wire

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pdeslaur/hl/bundle"
)

// Scope of the host layer. Service scopes are named after the service.
const ScopeHost = "host"

// Resolved is a bundle with every file reduced to its hash. It's what the
// agent receives; contents travel separately as blobs keyed by hash.
type Resolved struct {
	Host string `json:"host"`
	// Scope bounds removals: only manifest entries of this scope that are no
	// longer in the bundle are removed. A bundle that declares nothing removes
	// its scope from the host.
	Scope    string           `json:"scope"`
	Platform bundle.Platform  `json:"platform"`
	Packages []string         `json:"packages,omitempty"`
	Users    []bundle.User    `json:"users,omitempty"`
	Dirs     []bundle.Dir     `json:"dirs"`
	Files    []ResolvedFile   `json:"files"`
	Secrets  []ResolvedSecret `json:"secrets,omitempty"`
	Units    []bundle.Unit    `json:"units"`
	// Requires are the programs the bundle needs, at a version.
	Requires []bundle.Requirement `json:"requires,omitempty"`
	// PublicKeys are keys whose public halves the agent reports once
	// applied.
	PublicKeys []bundle.PublicKey `json:"publicKeys,omitempty"`
	// RemoveUsers are users the agent deletes, with their groups and homes,
	// once the scope's units are stopped and its files removed. Only an empty
	// bundle removes users.
	RemoveUsers []string `json:"removeUsers,omitempty"`
	// HoldMain applies the bundle without starting or restarting its main
	// units, or the units part of them: a move starts them once it restored
	// the scope's data.
	HoldMain bool `json:"holdMain,omitempty"`
	// PackagesOnly installs the bundle's packages and nothing else: no
	// users, files or units, and the scope isn't recorded as applied. A move
	// installs them on the new host before the old one lets go of the
	// service, since on MicroOS they wait for a reboot.
	PackagesOnly bool `json:"packagesOnly,omitempty"`
}

// Empty reports whether the bundle declares nothing. Users it removes don't
// count.
func (r *Resolved) Empty() bool {
	return len(r.Packages) == 0 && len(r.Users) == 0 && len(r.Dirs) == 0 &&
		len(r.Files) == 0 && len(r.Secrets) == 0 && len(r.Units) == 0
}

// ResolvedFile is a file of a Resolved bundle.
type ResolvedFile struct {
	Path    string          `json:"path"`
	Owner   string          `json:"owner"`
	Mode    bundle.Mode     `json:"mode"`
	Unit    string          `json:"unit,omitempty"`
	Reloads *bundle.Manager `json:"reloads,omitempty"`
	Trigger []string        `json:"trigger,omitempty"`
	// Interfaces are the VLAN interfaces the file defines.
	Interfaces []string `json:"interfaces,omitempty"`
	SHA256     string   `json:"sha256"`
	Sensitive  bool     `json:"sensitive,omitempty"`
	// Redacted is a sensitive file's contents with its secrets replaced, for
	// diffs: the agent keeps it in its manifest.
	Redacted string `json:"redacted,omitempty"`
}

// ResolvedSecret is a PodmanSecret whose value travels as a blob.
type ResolvedSecret struct {
	User   string `json:"user"`
	Name   string `json:"name"`
	Unit   string `json:"unit,omitempty"`
	SHA256 string `json:"sha256"`
}

// Manifest is what the agent applied last, kept in its state directory.
type Manifest struct {
	Version     int       `json:"version"`
	AgentSHA256 string    `json:"agentSHA256,omitempty"`
	Applied     time.Time `json:"applied"`
	// Scopes holds when each scope was last applied.
	Scopes map[string]time.Time    `json:"scopes,omitempty"`
	Files  map[string]ManifestFile `json:"files"`
	Units  []ManifestUnit          `json:"units"`
	// Users maps each user a bundle declared to its scope, so the agent only
	// removes users it created for that scope. A user stays until it's
	// removed, even once its scope is.
	Users map[string]string `json:"users,omitempty"`
	// Restarts maps each unit still to restart, because something it reads
	// changed, to its scope. The agent records a unit before it replaces
	// files, and forgets it once it restarted. Keys tell managers apart.
	Restarts map[string]string `json:"restarts,omitempty"`
}

// ManifestVersion is the current Manifest.Version.
const ManifestVersion = 1

// ManifestFile is a file the agent wrote or adopted.
type ManifestFile struct {
	SHA256  string          `json:"sha256"`
	Owner   string          `json:"owner"`
	Mode    bundle.Mode     `json:"mode"`
	Unit    string          `json:"unit,omitempty"`
	Reloads *bundle.Manager `json:"reloads,omitempty"`
	Scope   string          `json:"scope"`
	// Redacted is the ResolvedFile's, so a later plan can diff a sensitive
	// file without reading its secrets from disk.
	Redacted string `json:"redacted,omitempty"`
}

// ManifestUnit is a unit the agent started.
type ManifestUnit struct {
	bundle.Unit
	Scope string `json:"scope"`
}

// FileState is a path as found on disk.
type FileState struct {
	Exists bool        `json:"exists"`
	SHA256 string      `json:"sha256,omitempty"`
	Owner  string      `json:"owner,omitempty"`
	Mode   bundle.Mode `json:"mode,omitempty"`
}

// Observed is the output of `hl-agent manifest`.
type Observed struct {
	// Files covers the requested paths, and only those.
	Files map[string]FileState `json:"files"`
}

// ChangeKind classifies a Change.
type ChangeKind string

const (
	// Create writes a file or directory that doesn't exist, creates a user or
	// podman secret that doesn't, or installs a package.
	Create ChangeKind = "create"
	// Update rewrites a file, fixes the owner or mode of a file or directory,
	// enables lingering for an existing user, or replaces a podman secret.
	Update ChangeKind = "update"
	// Restore rewrites a file the manifest lists but that is missing, e.g.
	// after a JetKVM firmware update.
	Restore ChangeKind = "restore"
	// Adopt records a file that already matches without writing it.
	Adopt ChangeKind = "adopt"
	// Record updates the manifest's entry of a file that already matches,
	// e.g. the unit it restarts, without writing it.
	Record ChangeKind = "record"
	// Remove deletes a file of the bundle's scope that left the bundle, or
	// empties it if it holds an AppArmor profile's local rules. It also deletes
	// a podman secret hl wrote that its user's bundle no longer declares, or a
	// user in the bundle's RemoveUsers, with its group and home.
	Remove ChangeKind = "remove"
)

// Change is one difference between the bundle and the host.
type Change struct {
	Kind ChangeKind `json:"kind"`
	// Path is the path of a file or directory, or a label for what has none:
	// "user <name>", "podman secret <user>/<name>" or "package <name>".
	Path   string `json:"path"`
	Reason string `json:"reason,omitempty"`
	// Old holds the previous contents of a changed text file that is small,
	// so hl can show a diff. For a sensitive file, it's the redacted contents
	// the agent last wrote, and only if the file hasn't changed on the host since.
	Old []byte `json:"old,omitempty"`
}

// Writes reports whether the change modifies the host.
func (c Change) Writes() bool { return c.Kind != Adopt && c.Kind != Record }

// Action is a unit command the agent runs or would run.
type Action struct {
	Unit string `json:"unit"`
	// Verb is "start", "restart", "stop" or "disable"; or "run" for a file's
	// trigger, or a command that removing a file or a VLAN needs, whose
	// command line is in Unit.
	Verb string `json:"verb"`
	// Reason says why a start does something: "failed" for a failed unit.
	// Without one, a start leaves a running unit as it is and isn't a change.
	Reason string `json:"reason,omitempty"`
}

// Changes reports whether the action is a change: any but a start without a
// Reason.
func (a Action) Changes() bool { return a.Verb != "start" || a.Reason != "" }

// Report is what `hl-agent apply` did or would do to one bundle; it prints a
// JSON list of them, in the order the bundles were sent.
type Report struct {
	Scope   string   `json:"scope"`
	DryRun  bool     `json:"dryRun"`
	Changes []Change `json:"changes"`
	Actions []Action `json:"actions"`
	// PublicKeys are the public halves of the bundle's PublicKeys, by
	// Name, of those the host has generated.
	PublicKeys map[string]string `json:"publicKeys,omitempty"`
}

// Blob is the contents of one or more files, keyed by its sha256.
type Blob struct {
	SHA256 string
	Size   int64
	Open   func() (io.ReadCloser, error)
}

const (
	bundlesName = "bundles.json"
	blobPrefix  = "blobs/"
)

// WriteApply writes the stdin of `hl-agent apply`: the resolved bundles of
// one host, in the order they apply, then the blobs of all of them.
func WriteApply(w io.Writer, bundles []*Resolved, blobs []Blob) error {
	tw := tar.NewWriter(w)
	b, err := json.Marshal(bundles)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: bundlesName, Mode: 0o600, Size: int64(len(b))}); err != nil {
		return err
	}
	if _, err := tw.Write(b); err != nil {
		return err
	}
	for _, blob := range blobs {
		if err := writeBlob(tw, blob); err != nil {
			return fmt.Errorf("blob %s: %w", blob.SHA256, err)
		}
	}
	return tw.Close()
}

func writeBlob(tw *tar.Writer, blob Blob) error {
	rc, err := blob.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := tw.WriteHeader(&tar.Header{Name: blobPrefix + blob.SHA256, Mode: 0o600, Size: blob.Size}); err != nil {
		return err
	}
	n, err := io.Copy(tw, rc)
	if err != nil {
		return err
	}
	// The tar writer would only notice at the next entry, or when closed.
	if n != blob.Size {
		return fmt.Errorf("read %d bytes, want %d", n, blob.Size)
	}
	return nil
}

// ApplyReader reads the stdin of `hl-agent apply`.
type ApplyReader struct {
	tr *tar.Reader
}

// ReadApply reads the resolved bundles at the start of r. The blobs follow
// and are read with Next.
func ReadApply(r io.Reader) ([]*Resolved, *ApplyReader, error) {
	tr := tar.NewReader(r)
	hdr, err := tr.Next()
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", bundlesName, err)
	}
	if hdr.Name != bundlesName {
		return nil, nil, fmt.Errorf("first entry is %q, want %s", hdr.Name, bundlesName)
	}
	var bundles []*Resolved
	if err := json.NewDecoder(tr).Decode(&bundles); err != nil {
		return nil, nil, fmt.Errorf("decoding %s: %w", bundlesName, err)
	}
	return bundles, &ApplyReader{tr: tr}, nil
}

// Next returns the next blob's hash and contents, or io.EOF after the last.
func (a *ApplyReader) Next() (string, io.Reader, error) {
	hdr, err := a.tr.Next()
	if err != nil {
		return "", nil, err
	}
	sha, ok := strings.CutPrefix(hdr.Name, blobPrefix)
	if !ok || sha == "" {
		return "", nil, fmt.Errorf("unexpected entry %q", hdr.Name)
	}
	return sha, a.tr, nil
}

// Drain reads any remaining blobs so the sender isn't left blocked.
func (a *ApplyReader) Drain() error {
	for {
		_, r, err := a.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, r); err != nil {
			return err
		}
	}
}

// Status is the state of the units a scope last applied, as `hl-agent status`
// prints it, in the order the scopes were requested.
type Status struct {
	Scope string `json:"scope"`
	// Applied is when the scope was last applied, zero if never.
	Applied time.Time    `json:"applied"`
	Units   []UnitStatus `json:"units,omitempty"`
	// Errors holds managers' failures to report their units' state.
	Errors []string `json:"errors,omitempty"`
}

// UnitStatus is a unit's state as its manager reports it.
type UnitStatus struct {
	Name    string         `json:"name"`
	Manager bundle.Manager `json:"manager"`
	// Active is systemd's ActiveState, e.g. "active" or "failed". An init
	// script is "active" when its status exits 0, "inactive" otherwise.
	Active string `json:"active"`
	// Sub is systemd's SubState, e.g. "running" or "exited".
	Sub string `json:"sub,omitempty"`
	// Undeclared marks a failed unit the scope doesn't declare, found in a
	// user manager the scope owns, e.g. a container unit quadlet generated.
	Undeclared bool `json:"undeclared,omitempty"`
}

// OK reports whether the unit is active.
func (u UnitStatus) OK() bool { return u.Active == "active" }

// StoppedRun is what `hl-agent run-stopped` reads: a unit to run with the
// scope's main units stopped, such as one restoring or backing up its data.
type StoppedRun struct {
	Scope string      `json:"scope"`
	Unit  bundle.Unit `json:"unit"`
	// KeepStopped leaves the main units stopped after the unit succeeds, as
	// before a service leaves the host.
	KeepStopped bool `json:"keepStopped,omitempty"`
}
