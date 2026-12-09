package nfs

import (
	"bytes"
	"encoding/json"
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

// Host mirrors #Host.nas: a host's own options for the shares it mounts.
type Host struct {
	// Options replaces the lab's mount options, for shares without their
	// own.
	Options string `json:"options,omitempty"`
	// Tmpfs is a directory of a read-only root to mount a tmpfs on first.
	Tmpfs string `json:"tmpfs,omitempty"`
}

// Mounts returns the host module mounting shares, the NAS's by name, under
// Root, as h says. pods names, by share, the services whose pods mount it.
func (n *NAS) Mounts(shares []string, pods map[string][]string, h Host) *NFS {
	m := &NFS{Server: n.Server, Options: n.Options, Tmpfs: h.Tmpfs, Mounts: map[string]Mount{}}
	if h.Options != "" {
		m.Options = h.Options
	}
	for _, name := range shares {
		s := n.Shares[name]
		m.Mounts[Root+"/"+name] = Mount{Description: "NAS " + name + " share", Export: s.Export, Options: s.Options, Pods: pods[name]}
	}
	return m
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
