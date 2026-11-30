package nfs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/pdeslaur/hl/modules"
)

// Root holds the mount point of each share a host's services use, named
// after it: /mnt/nas/<share>.
const Root = "/mnt/nas"

// NAS mirrors schema.#NAS: the lab's NFS server and the shares it exports,
// by name.
type NAS struct {
	Server  string           `json:"server"`
	Options string           `json:"options"`
	Shares  map[string]Share `json:"shares"`
}

// Share mirrors schema.#NAS.shares: an export, and the mount options
// replacing the NAS's.
type Share struct {
	Export  string `json:"export"`
	Options string `json:"options,omitempty"`
}

// Ref mirrors schema.#NFSRef: a directory of a share, read-only for a
// volume setting ro.
type Ref struct {
	Share string `json:"share"`
	Path  string `json:"path,omitempty"`
	RO    bool   `json:"ro,omitempty"`
}

// Dir returns where the directory is on a host mounting the share.
func (r Ref) Dir() string {
	dir := Root + "/" + r.Share
	if r.Path != "" {
		dir += "/" + r.Path
	}
	return dir
}

// Sharer is a facet using shares of the NAS, such as a backup whose
// repository is on one.
type Sharer interface {
	Shares() []Ref
}

// Check returns an error naming the first of refs that isn't one of the
// NAS's shares, for a NAS that may be nil.
func (n *NAS) Check(refs []Ref) error {
	for _, r := range refs {
		if n == nil {
			return fmt.Errorf("share %s: the lab sets no nas", r.Share)
		}
		if _, ok := n.Shares[r.Share]; !ok {
			return fmt.Errorf("nas has no share %s", r.Share)
		}
	}
	return nil
}

// Mounts returns the host module mounting the shares refs name, under Root,
// skipping those Check refuses.
func (n *NAS) Mounts(refs []Ref) *NFS {
	m := &NFS{Server: n.Server, Options: n.Options, Mounts: map[string]Mount{}}
	for _, r := range refs {
		if s, ok := n.Shares[r.Share]; ok {
			m.Mounts[Root+"/"+r.Share] = Mount{Description: "NAS " + r.Share + " share", Export: s.Export, Options: s.Options}
		}
	}
	return m
}

// Merge returns the module mounting the shares of both, from one server with
// the same options.
func (n *NFS) Merge(other modules.Module) (modules.Module, error) {
	o := other.(*NFS)
	if n.Server != o.Server || n.Options != o.Options || n.Tmpfs != o.Tmpfs {
		return nil, fmt.Errorf("they mount from different NAS servers or with different options")
	}
	merged := &NFS{Server: n.Server, Options: n.Options, Tmpfs: n.Tmpfs, Mounts: maps.Clone(n.Mounts)}
	for _, where := range slices.Sorted(maps.Keys(o.Mounts)) {
		if prev, ok := merged.Mounts[where]; ok && !reflect.DeepEqual(prev, o.Mounts[where]) {
			return nil, fmt.Errorf("they mount different shares at %s", where)
		}
		merged.Mounts[where] = o.Mounts[where]
	}
	return merged, nil
}

// Path is a directory on the host, given as a path, or as a share of the
// NAS: {"nfs": {"share": ..., "path": ...}}.
type Path struct {
	Dir string
	NFS *Ref
}

// UnmarshalJSON decodes a path, or a share's directory.
func (p *Path) UnmarshalJSON(b []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
		var v struct {
			NFS Ref `json:"nfs"`
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			return err
		}
		*p = Path{Dir: v.NFS.Dir(), NFS: &v.NFS}
		return nil
	}
	*p = Path{}
	return json.Unmarshal(b, &p.Dir)
}
